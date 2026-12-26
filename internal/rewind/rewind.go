// Package rewind plans and applies a return to an earlier snapshot while
// keeping the changes the developer made.
package rewind

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/amragaey/guardrope/internal/snap"
)

// What will happen to a file.
const (
	Restore  = "restore"
	Remove   = "remove"
	Merge    = "merge"
	Back     = "back" // an edit of yours that the agent threw away
	Yours    = "yours"
	Unclear  = "unclear"
	Conflict = "conflict"
)

type Action struct {
	Path   string
	Kind   string
	now    snap.File // what the plan expects on disk
	mode   string
	result []byte
}

// Target is a point to go back to.
type Target struct {
	Tree  string
	Label string
	steps []step
	keep  func(who string) bool // changes to preserve
	only  map[string]bool       // limits an undo to the files the rewind touched
	Undo  bool
	Tasks int // later tasks whose work is undone as well
}

type step struct {
	from, to string
	who      map[string][]string
}

func stepsAfter(log []snap.Entry, i int) []step {
	prev := log[i].Tree
	var out []step
	for _, e := range log[i+1:] {
		if e.Tree != "" {
			out = append(out, step{prev, e.Tree, e.Who})
			prev = e.Tree
		}
	}
	return out
}

func keepYours(who string) bool { return who == snap.You }

// tasksAfter counts the messages the developer sent after entry i.
func tasksAfter(log []snap.Entry, i int) (n int) {
	for _, e := range log[i+1:] {
		if e.Kind == "start" && e.Session != "" {
			n++
		}
	}
	return n
}

func describeGood(e snap.Entry) string {
	return fmt.Sprintf("%d passing in `%s` at %s", e.Passed, e.Note, e.Time.Local().Format("15:04 on 2 Jan"))
}

// at builds the target for entry i, or false if it is not a restore point.
func at(log []snap.Entry, i int) (Target, bool) {
	e := log[i]
	if e.Good != "" {
		// The tests ran against the files as they were when the command started.
		for j := i; j >= 0; j-- {
			if o := log[j]; o.Kind == "open" && o.Session == e.Session && o.Call == e.Call && o.Tree == e.Good {
				return Target{Tree: e.Good, Label: "the last good state: " + describeGood(e), steps: stepsAfter(log, j), keep: keepYours, Tasks: tasksAfter(log, j)}, true
			}
		}
	}
	if e.Kind == "start" && e.Tree != "" {
		return Target{Tree: e.Tree, Label: "the start of the task at " + e.Time.Local().Format("15:04 on 2 Jan") + " (not known to be good)", steps: stepsAfter(log, i), keep: keepYours, Tasks: tasksAfter(log, i)}, true
	}
	return Target{}, false
}

// Find picks a target: a given entry, the last undoable rewind, the start of
// the task, or by default the newest state whose tests passed.
func Find(log []snap.Entry, id string, start, undo bool) (Target, error) {
	for i := len(log) - 1; i >= 0; i-- {
		e := log[i]
		switch {
		case undo:
			if e.Kind == snap.Rewound {
				only := map[string]bool{}
				for _, p := range e.Who[snap.Rewound] {
					only[p] = true
				}
				first := step{e.From, e.Tree, map[string][]string{snap.Rewound: e.Who[snap.Rewound]}}
				return Target{Tree: e.From, Label: "the state before the last rewind", only: only, Undo: true,
					steps: append([]step{first}, stepsAfter(log, i)...),
					keep:  func(who string) bool { return who != snap.Rewound }}, nil
			}
		case id != "":
			if e.ID == id {
				if t, ok := at(log, i); ok {
					return t, nil
				}
				return Target{}, fmt.Errorf("%s is not a restore point", id)
			}
		case start:
			if e.Kind == "start" {
				if t, ok := at(log, i); ok {
					return t, nil
				}
			}
		default:
			if e.Good != "" {
				if t, ok := at(log, i); ok {
					return t, nil
				}
			}
		}
	}
	switch {
	case undo:
		return Target{}, errors.New("there is no rewind to undo")
	case id != "":
		return Target{}, fmt.Errorf("no restore point with id %s", id)
	case start:
		return Target{}, errors.New("no snapshots have been taken here yet")
	}
	return Find(log, "", true, false) // no passing tests seen: offer the start of the task
}

// Plan compares the target with the current snapshot. It changes nothing.
func Plan(ctx context.Context, s *snap.Store, t Target, current string, includeUnclear bool) ([]Action, error) {
	changes, err := s.Diff(ctx, t.Tree, current)
	if err != nil {
		return nil, err
	}
	type tally struct{ keep, revert, unclear bool }
	seen := map[string]*tally{}
	for _, st := range t.steps {
		for who, paths := range st.who {
			for _, p := range paths {
				if seen[p] == nil {
					seen[p] = &tally{}
				}
				switch {
				case t.keep(who):
					seen[p].keep = true
				case who == snap.Unclear && !includeUnclear:
					seen[p].unclear = true
				default:
					seen[p].revert = true
				}
			}
		}
	}
	// A file can look as it did at the target because the agent threw away your edit.
	differs, same := map[string]bool{}, map[string]bool{}
	for _, c := range changes {
		differs[c.Path] = true
	}
	var paths []string
	for p, y := range seen {
		if y.keep && y.revert && !y.unclear && !differs[p] && !t.Undo {
			paths, same[p] = append(paths, p), true
		}
	}
	sort.Strings(paths)
	files, err := s.Files(ctx, t.Tree, paths)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		changes = append(changes, snap.Change{Path: p, Old: files[p], New: files[p]})
	}
	diffs := make([]map[string]snap.Change, len(t.steps)) // loaded only when merging
	blob := func(f snap.File) ([]byte, error) {
		m, err := s.Blobs(ctx, []string{f.Hash})
		return m[f.Hash], err
	}
	var out []Action
	for _, c := range changes {
		if t.only != nil && !t.only[c.Path] || c.Old.Mode == "160000" || c.New.Mode == "160000" {
			continue
		}
		a := Action{Path: c.Path, now: c.New, mode: c.Old.Mode}
		y := seen[c.Path]
		switch {
		case y == nil || y.unclear: // no record of who did it counts as unclear
			a.Kind = Unclear
		case !y.revert:
			a.Kind = Yours
		case !y.keep:
			a.Kind = Restore
			if c.Old.Hash == "" {
				a.Kind = Remove
			} else if a.result, err = blob(c.Old); err != nil {
				return nil, err
			}
		default:
			// Both changed it: start from the target and replay only the kept changes.
			f, ok := c.Old, true
			var data []byte
			if f.Hash != "" {
				if data, err = blob(f); err != nil {
					return nil, err
				}
			}
			for i, st := range t.steps {
				kept := false
				for who, paths := range st.who {
					kept = kept || t.keep(who) && contains(paths, c.Path)
				}
				if !kept || !ok {
					continue
				}
				if diffs[i] == nil {
					d, err := s.Diff(ctx, st.from, st.to)
					if err != nil {
						return nil, err
					}
					diffs[i] = map[string]snap.Change{}
					for _, x := range d {
						diffs[i][x.Path] = x
					}
				}
				d, found := diffs[i][c.Path]
				if !found {
					continue
				}
				if f.Hash == d.Old.Hash { // nothing to combine: take the kept version whole
					f, data = d.New, nil
					if f.Hash != "" {
						if data, err = blob(f); err != nil {
							return nil, err
						}
					}
					continue
				}
				if f.Hash == "" || d.Old.Hash == "" || d.New.Hash == "" || d.New.Mode == "120000" || f.Mode == "120000" {
					ok = false
					continue
				}
				base, err := blob(d.Old)
				if err != nil {
					return nil, err
				}
				theirs, err := blob(d.New)
				if err != nil {
					return nil, err
				}
				if data, ok, err = s.Merge(ctx, data, base, theirs); err != nil {
					return nil, err
				}
				f = snap.File{Mode: d.New.Mode, Hash: snap.HashOf(data, d.New.Hash)}
			}
			switch {
			case !ok:
				a.Kind = Conflict
			case f == c.New:
				a.Kind = Yours // only the developer's version remains, and it is already there
			case f.Hash == "":
				a.Kind = Remove
			default:
				a.Kind, a.mode, a.result = Merge, f.Mode, data
				if same[c.Path] {
					a.Kind = Back
				}
			}
			if same[c.Path] && a.Kind == Yours {
				continue // you undid it yourself
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Changes reports whether an action writes to the disk.
func (a Action) Changes() bool {
	return a.Kind == Restore || a.Kind == Remove || a.Kind == Merge || a.Kind == Back
}

// errNotDir: a parent has become a file, so the path itself is absent.
var errNotDir = syscall.ENOTDIR

// onDisk reads a file the way the snapshot recorded it.
func onDisk(path, like string) (snap.File, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir) {
		return snap.File{}, nil
	}
	if err != nil {
		return snap.File{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		l, err := os.Readlink(path)
		return snap.File{Mode: "120000", Hash: snap.HashOf([]byte(l), like)}, err
	}
	if !st.Mode().IsRegular() {
		return snap.File{Mode: "other"}, nil
	}
	b, err := os.ReadFile(path)
	mode := "100644"
	if st.Mode()&0o100 != 0 {
		mode = "100755"
	}
	return snap.File{Mode: mode, Hash: snap.HashOf(b, like)}, err
}

// safeParent makes sure no parent folder is a symlink leading elsewhere.
func safeParent(root, path string) error {
	dir := root
	parts := strings.Split(filepath.Dir(path), string(filepath.Separator))
	for _, p := range parts {
		if p == "." {
			continue
		}
		dir = filepath.Join(dir, p)
		st, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // it will be created as a real folder
		}
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
	}
	return nil
}

// Apply carries out the plan. Each file is checked again just before it is
// replaced; one that has changed since the plan is skipped and returned.
func Apply(root string, plan []Action) (done []string, skipped map[string]error) {
	skipped = map[string]error{}
	// Removals first, so a file can take the place of a removed folder.
	for _, removing := range []bool{true, false} {
		for _, a := range plan {
			if !a.Changes() || (a.Kind == Remove) != removing {
				continue
			}
			if err := applyOne(root, a); err != nil {
				skipped[a.Path] = err
			} else {
				done = append(done, a.Path)
			}
		}
	}
	return done, skipped
}

var errChanged = errors.New("it changed after the preview")

func applyOne(root string, a Action) error {
	path := filepath.Join(root, a.Path)
	if err := safeParent(root, a.Path); err != nil {
		return err
	}
	like := a.now.Hash
	if like == "" {
		like = strings.Repeat("0", 40)
	}
	check := func() error {
		cur, err := onDisk(path, like)
		if err != nil {
			return err
		}
		if cur != a.now {
			return errChanged
		}
		return nil
	}
	if a.Kind == Remove {
		if err := check(); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		for d := filepath.Dir(path); d != root; d = filepath.Dir(d) {
			if os.Remove(d) != nil { // stops at the first folder that is not empty
				break
			}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".guardrope-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if a.mode == "120000" {
		tmp.Close()
		if err := errors.Join(os.Remove(name), os.Symlink(string(a.result), name)); err != nil {
			return err
		}
	} else {
		perm := os.FileMode(0o644)
		if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() {
			perm = st.Mode().Perm() &^ 0o111
		}
		if a.mode == "100755" {
			perm |= 0o111 & (perm >> 2) // executable for whoever can read it
		}
		_, err = tmp.Write(a.result)
		if err := errors.Join(err, tmp.Chmod(perm), tmp.Sync(), tmp.Close()); err != nil {
			return err
		}
	}
	if err := check(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Preview describes a plan for people.
func Preview(plan []Action) string {
	var b bytes.Buffer
	for _, g := range [][2]string{
		{Restore, "Restore"}, {Remove, "Remove (created by the agent)"}, {Merge, "Undo the agent's part and keep yours"},
		{Back, "Bring back (your edits that the agent threw away)"},
		{Yours, "Leave alone: your changes"}, {Conflict, "Leave alone: you and the agent changed the same lines"},
		{Unclear, "Leave alone: can't tell who changed it (--include-unclear restores these)"},
	} {
		var paths []string
		for _, a := range plan {
			if a.Kind == g[0] {
				paths = append(paths, a.Path)
			}
		}
		if len(paths) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", g[1])
		for i, p := range paths {
			if i == 30 {
				fmt.Fprintf(&b, "  … and %d more\n", len(paths)-i)
				break
			}
			fmt.Fprintf(&b, "  %s\n", p)
		}
	}
	return b.String()
}
