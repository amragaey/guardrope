package snap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/amragaey/guardrope/internal/text"
)

// MaxFile is the largest untracked file worth copying.
const MaxFile = 50 << 20

// ErrBusy means another hook held the store for too long.
var ErrBusy = errors.New("the snapshot store is busy")

// ErrNotReady means the first snapshot has not been taken yet.
var ErrNotReady = errors.New("the first snapshot is not ready")

// Who made a change.
const (
	Agent   = "agent"
	You     = "you"
	Unclear = "unclear"
	Rewound = "rewind"
)

// Entry is one line of the project's timeline.
type Entry struct {
	ID      string              `json:"id"`
	Time    time.Time           `json:"t"`
	Kind    string              `json:"k"` // start, open, close, batch, gap, now, rewind
	Tree    string              `json:"tree,omitempty"`
	Who     map[string][]string `json:"who,omitempty"` // changes since the previous snapshot
	Session string              `json:"s,omitempty"`
	Agent   string              `json:"a,omitempty"`
	Call    string              `json:"call,omitempty"`
	Tool    string              `json:"tool,omitempty"`
	Command string              `json:"cmd,omitempty"`
	File    string              `json:"file,omitempty"`
	Good    string              `json:"good,omitempty"` // snapshot that passed its tests
	Note    string              `json:"note,omitempty"`
	Check   string              `json:"check,omitempty"`
	Passed  int                 `json:"passed,omitempty"`
	From    string              `json:"from,omitempty"` // rewind: the state before it
	Skipped []string            `json:"skipped,omitempty"`
}

type Store struct {
	Root string // the project folder being recorded
	dir  string
}

func (s *Store) gitDir() string  { return filepath.Join(s.dir, "git") }
func (s *Store) logPath() string { return filepath.Join(s.dir, "log.jsonl") }

// For finds the store for a project: its repository root, or the folder itself.
func For(ctx context.Context, home, project string) (*Store, error) {
	root := project
	if b, err := projectGit(ctx, project, "rev-parse", "--show-toplevel"); err == nil {
		root = strings.TrimSuffix(string(b), "\n")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if h, _ := os.UserHomeDir(); root == h || root == "/" {
		return nil, fmt.Errorf("%s is too broad to snapshot", root)
	}
	return &Store{Root: root, dir: filepath.Join(home, "snapshots", text.Hash(root))}, nil
}

// Lock serialises work on the store. Hooks run in parallel.
func (s *Store) Lock(wait time.Duration) (func(), error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(wait); ; time.Sleep(3 * time.Millisecond) {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return func() { f.Close() }, nil // closing releases the lock
		}
		if time.Now().After(end) {
			f.Close()
			return nil, ErrBusy
		}
	}
}

func (s *Store) Ready() bool {
	_, err := os.Stat(filepath.Join(s.dir, "ready"))
	return err == nil
}

// Prepare creates the store. The caller holds the lock. With quick set, it
// gives up with ErrNotReady when every file would have to be read.
func (s *Store) Prepare(ctx context.Context, quick bool) error {
	if s.Ready() {
		return nil
	}
	if err := os.RemoveAll(s.gitDir()); err != nil { // an earlier attempt that did not finish
		return err
	}
	format, objects, index, exclude := "sha1", "", "", ""
	inGit := false
	if b, err := projectGit(ctx, s.Root, "rev-parse", "--path-format=absolute", "--show-object-format",
		"--git-path", "objects", "--git-path", "index", "--git-path", "info/exclude"); err == nil {
		if f := strings.Split(strings.TrimSpace(string(b)), "\n"); len(f) == 4 {
			format, objects, index, exclude, inGit = f[0], f[1], f[2], f[3], true
		}
	}
	if err := os.MkdirAll(s.gitDir(), 0o700); err != nil {
		return err
	}
	if _, err := s.git(ctx, nil, "init", "-q", "--template=", "--object-format="+format); err != nil {
		return err
	}
	for _, kv := range [][2]string{{"core.autocrlf", "false"}, {"core.safecrlf", "false"}, {"core.fsmonitor", "false"},
		{"core.untrackedCache", "false"}, {"core.splitIndex", "false"}, {"core.precomposeUnicode", "false"}, {"core.sparseCheckout", "false"},
		{"gc.auto", "0"}, {"maintenance.auto", "false"}} {
		if _, err := s.git(ctx, nil, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	info := filepath.Join(s.gitDir(), "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return err
	}
	// Store exact bytes: no line-ending changes, no filters such as Git LFS.
	if err := os.WriteFile(filepath.Join(info, "attributes"), []byte("* -text -eol -ident -filter -working-tree-encoding\n"), 0o600); err != nil {
		return err
	}
	ignore, _ := os.ReadFile(exclude)
	if !inGit {
		ignore = []byte("node_modules/\n.venv/\nvenv/\n__pycache__/\n")
	}
	if err := os.WriteFile(filepath.Join(info, "exclude"), ignore, 0o600); err != nil {
		return err
	}

	if inGit {
		alt := filepath.Join(s.gitDir(), "objects", "info")
		if err := os.MkdirAll(alt, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(alt, "alternates"), []byte(objects+"\n"), 0o600); err != nil {
			return err
		}
		if s.seed(ctx, index) != nil {
			_ = os.Remove(filepath.Join(s.gitDir(), "index"))
			if quick {
				return ErrNotReady
			}
			// Tracked files that are also ignored must still be recorded.
			tracked, err := projectGit(ctx, s.Root, "ls-files", "-z")
			if err != nil {
				return err
			}
			var there []string
			for _, p := range split(tracked) {
				if st, err := os.Lstat(filepath.Join(s.Root, p)); err == nil && !st.IsDir() {
					there = append(there, p)
				}
			}
			if len(there) > 0 {
				if _, err := s.git(ctx, join(there), "update-index", "--add", "-z", "--stdin"); err != nil {
					return err
				}
			}
		}
	} else if quick {
		return ErrNotReady
	}
	if _, _, err := s.capture(ctx, ""); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "ready"), nil, 0o600)
}

// seed starts from a copy of the project's index, so unchanged files need no
// reading. Entries whose stored form differs from the file on disk are dropped
// and read again.
func (s *Store) seed(ctx context.Context, index string) error {
	st, err := os.Stat(index)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	ours := filepath.Join(s.gitDir(), "index")
	if err := os.WriteFile(ours, b, 0o600); err != nil {
		return err
	}
	if err := os.Chtimes(ours, st.ModTime(), st.ModTime()); err != nil { // git relies on this time to spot recent edits
		return err
	}
	if u, err := s.git(ctx, nil, "ls-files", "-u"); err != nil || len(u) > 0 {
		return errors.Join(err, errors.New("unmerged index"))
	}
	drop := map[string]bool{}
	tags, err := s.git(ctx, nil, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for _, l := range split(tags) {
		if len(l) > 2 && l[0] >= 'a' && l[0] <= 'z' { // marked "assume unchanged"
			drop[l[2:]] = true
		}
	}
	eol, err := projectGit(ctx, s.Root, "ls-files", "--eol", "-z")
	if err != nil {
		return err
	}
	for _, l := range split(eol) {
		meta, path, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if ok && len(f) >= 2 && strings.TrimPrefix(f[0], "i/") != strings.TrimPrefix(f[1], "w/") && f[1] != "w/" {
			drop[path] = true
		}
	}
	list, err := s.git(ctx, nil, "ls-files", "-z")
	if err != nil {
		return err
	}
	c, err := s.attrs(ctx, list)
	if err != nil {
		return err
	}
	for _, p := range c {
		drop[p] = true
	}
	if len(drop) == 0 {
		return nil
	}
	var paths []string
	for p := range drop {
		paths = append(paths, p)
	}
	if _, err := s.git(ctx, join(paths), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
		return err
	}
	var there []string
	for _, p := range paths {
		if st, err := os.Lstat(filepath.Join(s.Root, p)); err == nil && !st.IsDir() {
			there = append(there, p)
		}
	}
	if len(there) == 0 {
		return nil
	}
	_, err = s.git(ctx, join(there), "update-index", "--add", "-z", "--stdin")
	return err
}

// attrs returns the files that a filter such as Git LFS rewrites.
func (s *Store) attrs(ctx context.Context, list []byte) ([]string, error) {
	c := exec.CommandContext(ctx, "git", "check-attr", "-z", "--stdin", "filter", "ident", "working-tree-encoding")
	c.Dir, c.Env = s.Root, environ()
	c.Stdin = bytes.NewReader(list)
	b, err := output(c)
	if err != nil {
		return nil, err
	}
	var out []string
	f := split(b)
	for i := 0; i+2 < len(f); i += 3 {
		if f[i+2] != "unspecified" && f[i+2] != "unset" {
			out = append(out, f[i])
		}
	}
	return out, nil
}

// capture brings our index up to date with the disk and returns the snapshot.
// skipped lists what could not be recorded. With only set, just that file is
// checked, which is much faster in a large project.
func (s *Store) capture(ctx context.Context, only string) (tree string, skipped []string, err error) {
	locks, _ := filepath.Glob(filepath.Join(s.gitDir(), "*.lock"))
	for _, l := range locks { // we hold the store lock, so these are left from a killed run
		_ = os.Remove(l)
	}
	args := []string{"--literal-pathspecs", "ls-files", "-z", "-o", "-m", "-d", "--exclude-standard"}
	if only != "" {
		args = append(args, "--", only)
	}
	b, err := s.git(ctx, nil, args...)
	if err != nil {
		return "", nil, err
	}
	seen := map[string]bool{}
	var update, remove []string
	linked := map[string]bool{".": false}
	for _, p := range split(b) {
		if seen[p] {
			continue
		}
		seen[p] = true
		if strings.HasSuffix(p, "/") { // a nested repository
			skipped = append(skipped, p)
			continue
		}
		if s.behindLink(filepath.Dir(p), linked) {
			remove = append(remove, p) // its folder became a symlink, so the file itself is gone
			continue
		}
		st, err := os.Lstat(filepath.Join(s.Root, p))
		if err == nil && st.IsDir() {
			continue // a submodule: its files belong to another repository
		}
		if err == nil && st.Size() > MaxFile {
			skipped = append(skipped, p)
			continue
		}
		if err == nil && !st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0 {
			continue // sockets and pipes
		}
		update = append(update, p)
	}
	if len(remove) > 0 {
		if _, err := s.git(ctx, join(remove), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
			return "", skipped, err
		}
	}
	if len(update) > 0 {
		if _, err := s.git(ctx, join(update), "update-index", "--add", "--remove", "--replace", "-z", "--stdin"); err != nil {
			return "", skipped, err
		}
	}
	t, err := s.git(ctx, nil, "write-tree")
	if err != nil && s.heal(ctx) == nil {
		t, err = s.git(ctx, nil, "write-tree")
	}
	return strings.TrimSpace(string(t)), skipped, err
}

// heal stores files again whose contents have gone missing. We borrow objects
// from the project's repository, and "git gc" may delete them there.
func (s *Store) heal(ctx context.Context) error {
	list, err := s.git(ctx, nil, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	paths := map[string][]string{}
	var ask strings.Builder
	for _, l := range split(list) {
		meta, path, _ := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if len(f) != 3 || f[0] == "160000" { // submodules point into another repository
			continue
		}
		if paths[f[1]] == nil {
			ask.WriteString(f[1] + "\n")
		}
		paths[f[1]] = append(paths[f[1]], path)
	}
	b, err := s.git(ctx, []byte(ask.String()), "cat-file", "--batch-check")
	if err != nil {
		return err
	}
	var gone, there []string
	for _, l := range strings.Split(string(b), "\n") {
		if hash, ok := strings.CutSuffix(l, " missing"); ok {
			gone = append(gone, paths[hash]...)
		}
	}
	if len(gone) == 0 {
		return errors.New("nothing is missing")
	}
	for _, p := range gone {
		if st, err := os.Lstat(filepath.Join(s.Root, p)); err == nil && !st.IsDir() {
			there = append(there, p)
		}
	}
	if _, err := s.git(ctx, join(gone), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
		return err
	}
	if len(there) > 0 {
		_, err = s.git(ctx, join(there), "update-index", "--add", "-z", "--stdin")
	}
	return err
}

// readable reports whether every folder of a snapshot can still be read.
func (s *Store) readable(ctx context.Context, tree string) bool {
	_, err := s.git(ctx, nil, "ls-tree", "-r", "--name-only", "-z", tree)
	return err == nil
}

// inside returns a file's path within the project, or "" when it is elsewhere.
func (s *Store) inside(file string) string {
	if d, err := filepath.EvalSymlinks(filepath.Dir(file)); err == nil {
		file = filepath.Join(d, filepath.Base(file))
	}
	rel, err := filepath.Rel(s.Root, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

// unchanged records the end of a call that touched nothing in this project.
func (s *Store) unchanged(e Entry, log []Entry) (Entry, []Entry, error) {
	e, err := s.Record(e)
	return e, append(log, e), err
}

// behindLink reports whether a folder is, or lies inside, a symlink.
func (s *Store) behindLink(dir string, known map[string]bool) bool {
	if v, ok := known[dir]; ok {
		return v
	}
	st, err := os.Lstat(filepath.Join(s.Root, dir))
	known[dir] = err == nil && st.Mode()&os.ModeSymlink != 0 || s.behindLink(filepath.Dir(dir), known)
	return known[dir]
}

// Log returns the project's timeline, oldest first.
func (s *Store) Log() ([]Entry, error) {
	b, err := os.ReadFile(s.logPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e Entry
		if len(l) > 0 && json.Unmarshal(l, &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// Record appends an entry. The caller holds the lock.
func (s *Store) Record(e Entry) (Entry, error) {
	e.Time = time.Now().UTC()
	e.ID = text.Hash(fmt.Sprint(e.Time.UnixNano(), e.Kind, e.Tree, e.Call, os.Getpid()))[:6]
	b, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	f, err := os.OpenFile(s.logPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return e, err
	}
	_, err = f.Write(append(b, '\n'))
	return e, errors.Join(err, f.Close())
}

// Take snapshots the project, attributes whatever changed since the previous
// snapshot, and records e. Files listed in rewound were changed by Rewind
// itself. The caller holds the lock.
func (s *Store) Take(ctx context.Context, e Entry, rewound ...string) (Entry, []Entry, error) {
	log, err := s.Log()
	if err != nil {
		return e, nil, err
	}
	only := ""
	if e.Kind == "close" && e.Tool == "edit" {
		// Anything else that changed meanwhile is found by the next full snapshot.
		if only = s.inside(e.File); only == "" {
			return s.unchanged(e, log)
		}
	}
	if e.Tree, e.Skipped, err = s.capture(ctx, only); err != nil {
		return e, log, err
	}
	last, gap := "", false
	for _, x := range log {
		if x.Tree != "" {
			last, gap = x.Tree, false
		} else if x.Kind == "gap" {
			gap = true
		}
	}
	if last != "" {
		changes, err := s.Diff(ctx, last, e.Tree)
		if err != nil {
			if ctx.Err() != nil || s.readable(ctx, last) {
				return e, log, err
			}
			// The previous snapshot was lost to a "git gc", so what changed since is unknown.
			g, err := s.Record(Entry{Kind: "gap", Session: e.Session, Note: "the previous snapshot is no longer readable"})
			if err != nil {
				return e, log, err
			}
			log, changes = append(log, g), nil
		}
		mine := map[string]bool{}
		for _, p := range rewound {
			mine[p] = true
		}
		blame := attribute(e, log, gap, s.Root)
		for _, c := range changes {
			if e.Who == nil {
				e.Who = map[string][]string{}
			}
			w := blame(c.Path)
			if mine[c.Path] {
				w = Rewound
			}
			e.Who[w] = append(e.Who[w], c.Path)
		}
	}
	e, err = s.Record(e)
	return e, append(log, e), err
}
