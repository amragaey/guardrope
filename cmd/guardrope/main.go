// Command guardrope watches a coding agent and blocks steps that are going wrong.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/amragaey/guardrope/internal/claude"
	"github.com/amragaey/guardrope/internal/core"
	"github.com/amragaey/guardrope/internal/detect"
	"github.com/amragaey/guardrope/internal/install"
	"github.com/amragaey/guardrope/internal/store"
	"github.com/amragaey/guardrope/internal/text"
)

// version is set by the release build.
var version = "dev"

const usage = `guardrope watches Claude Code and blocks steps that are going wrong.

  guardrope demo                   see it work in a temporary folder
  guardrope install [--global]     add the hooks to this project, or to every project
  guardrope uninstall [--global]   remove them again
  guardrope status                 show whether the hooks are installed here
  guardrope report [--all]         list trips in this project, or everywhere
  guardrope allow <id>             permit what a trip blocked, for that session

  guardrope rewind                 preview, then return to the last state whose tests passed
      --start                      return to the start of the task instead
      --to <id>                    return to a point listed by "guardrope snapshots"
      --undo                       undo the last rewind
      --dry-run, --yes             only preview, or skip the question
      --include-unclear            also restore files when it's unclear who changed them
  guardrope snapshots              list the points you can return to
`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		return
	}
	if args[0] == "hook" {
		hook()
		return
	}
	var err error
	switch args[0] {
	case "rewind":
		err = rewindCommand(args[1:])
	case "demo":
		err = demo()
	case "snapshots":
		err = snapshotsCommand()
	case "prepare": // started in the background by a hook
		err = prepareCommand(args[1:])
	case "tidy": // started in the background by a hook
		err = tidyCommand()
	default:
		err = command(args[0], args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "guardrope:", err)
		os.Exit(1)
	}
}

// hook handles one event. Whatever goes wrong here, the agent carries on:
// it prints nothing, exits 0 and records the error.
func hook() {
	st, err := store.Open()
	if err != nil {
		return
	}
	var session atomic.Value
	session.Store("")
	defer func() {
		if r := recover(); r != nil {
			st.LogError(session.Load().(string), r)
		}
	}()
	time.AfterFunc(patience*2*time.Second, func() {
		st.LogError(session.Load().(string), "gave up after 2 seconds")
		os.Exit(0)
	})
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		st.LogError("", err)
		return
	}
	in, ok, err := claude.Parse(raw)
	if err != nil {
		st.LogError("", err)
		return
	}
	if !ok {
		return
	}
	session.Store(in.Session)
	out, err := handle(st, in)
	if err != nil {
		st.LogError(in.Session, err)
	}
	os.Stdout.Write(out)
}

func handle(st *store.Store, in core.Input) ([]byte, error) {
	if os.Getenv("GUARDROPE_TEST_CRASH") != "" {
		panic("test crash")
	}
	if n := st.Errors(in.Session); n >= store.MaxErrors {
		if in.Kind == "end" && !st.ToldOff(in.Session) {
			st.LogError(in.Session, store.OffNote)
			return claude.Message("Guardrope hit repeated internal errors and is off for this session. See " + filepath.Join(st.Dir(), "errors")), nil
		}
		return nil, nil
	}
	switch in.Kind {
	case "prompt":
		record(st, in)
		tidyLater(st.Dir())
		earlier, err := st.Task(in.Session)
		if err != nil {
			return nil, err
		}
		return nil, st.Append(in.Session, core.Event{Kind: "prompt", Project: in.Project, Topics: topics(in, earlier), Made: made(earlier)})
	case "batch":
		record(st, in)
	case "after":
		record(st, in)
		if in.Ignore {
			return nil, nil
		}
		return nil, st.Append(in.Session, detect.Describe(in))
	case "before":
		if record(st, in) {
			if err := st.Append(in.Session, core.Event{Kind: "outside"}); err != nil {
				return nil, err
			}
		}
		task, err := st.Task(in.Session)
		if err != nil {
			return nil, err
		}
		targets(&in)
		if len(in.Made) > 0 {
			if err := st.Append(in.Session, core.Event{Kind: "made", Made: in.Made}); err != nil {
				return nil, err
			}
		}
		trip := detect.Before(in, task, st.Allowed(in.Session))
		if trip == nil {
			if t := detect.Touches(in, task); len(t) > 0 {
				return nil, st.Append(in.Session, core.Event{Kind: "touched", Touched: t})
			}
			return nil, nil
		}
		var id [3]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, err
		}
		trip.ID = hex.EncodeToString(id[:])
		label := in.Command
		if label == "" {
			label = in.File
		}
		if err := st.Append(in.Session, core.Event{Kind: "trip", Agent: in.Agent, Project: in.Project, Label: text.Short(label, 120), Trip: trip}); err != nil {
			return nil, err // an unlogged trip could not be allowed or escalated
		}
		return claude.Deny(*trip), nil
	case "end":
		task, err := st.Task(in.Session)
		if err != nil {
			return nil, err
		}
		trips, touched := detect.Unreported(task), touched(task)
		if len(trips)+len(touched) == 0 {
			return nil, nil
		}
		if err := st.Append(in.Session, core.Event{Kind: "summary"}); err != nil {
			return nil, err
		}
		var parts []string
		if len(trips) > 0 {
			s := fmt.Sprintf("Guardrope blocked %d step(s) in this task:", len(trips))
			for _, t := range trips {
				s += fmt.Sprintf("\n  %s  %s: %s", t.ID, t.Kind, t.Reason)
			}
			parts = append(parts, s+"\nDetails: guardrope report. To permit one: guardrope allow <id>. To go back to the last good state: guardrope rewind")
		}
		if len(touched) > 0 {
			s := "Guardrope: the agent changed files you didn't mention, so take a look:"
			for _, p := range touched {
				if rel, err := filepath.Rel(in.Project, p); err == nil && filepath.IsLocal(rel) {
					p = rel
				}
				s += "\n  " + map[string]string{text.CI: "CI pipeline", text.Lock: "lock file"}[text.Protected(p)] + ": " + text.Short(p, 80)
			}
			parts = append(parts, s)
		}
		return claude.Message(strings.Join(parts, "\n")), nil
	}
	return nil, nil
}

// touched returns the CI and lock files that really changed after the agent set
// out to change them, and that the developer has not been told about yet.
func touched(task []core.Event) (out []string) {
	for _, e := range task {
		if e.Kind == "summary" {
			out = nil
		}
		for _, p := range e.Touched {
			st, err := os.Stat(p)
			// A second of slack, as some file systems store times that coarsely.
			changed := errors.Is(err, os.ErrNotExist) || err == nil && st.ModTime().After(e.Time.Add(-time.Second))
			if changed && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// topics lists what the developer has brought up in this session so far.
func topics(in core.Input, earlier []core.Event) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ts []string) {
		for _, t := range ts {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	for _, e := range earlier {
		add(e.Topics)
	}
	out = slices.DeleteFunc(out, func(t string) bool { return t == text.Repeat })
	delete(seen, text.Repeat)
	add(text.Topics(in.Prompt))
	add(text.Topics(in.Context))
	return out
}

// made carries the files the agent created over to the next task.
func made(earlier []core.Event) (out []string) {
	for _, e := range earlier {
		out = append(out, e.Made...)
	}
	return out
}

// targets fills in which existing files a call is about to change.
func targets(in *core.Input) {
	var all []text.Target
	switch in.Tool {
	case "edit":
		all = []text.Target{{Path: in.File}}
	case "shell":
		all = text.Targets(in.Command)
	}
	for _, t := range all {
		p := t.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(in.Dir, p)
		}
		st, err := os.Stat(p)
		if err != nil {
			if !t.Deleted && (text.IsTest(p) || text.Protected(p) != "") {
				in.Made = append(in.Made, p)
			}
			continue // new, or a pattern we can't read
		}
		in.Targets = append(in.Targets, core.Target{Path: p, Deleted: t.Deleted})
		if in.Tool == "edit" && in.Old == "" && st.Size() < 1<<20 && text.IsTest(p) { // a whole-file write
			b, _ := os.ReadFile(p)
			in.Old = string(b)
		}
	}
}

func command(name string, args []string) error {
	flag := func(f string) bool {
		for _, a := range args {
			if a == f {
				return true
			}
		}
		return false
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") && a != "--global" && a != "--all" {
			return fmt.Errorf("unknown option %s", a)
		}
	}
	st, err := store.Open()
	if err != nil {
		return err
	}
	project, err := projectRoot()
	if err != nil {
		return err
	}
	settings := filepath.Join(project, ".claude", "settings.local.json")
	where := "this project"
	if flag("--global") {
		dir := os.Getenv("CLAUDE_CONFIG_DIR")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, ".claude")
		}
		settings, where = filepath.Join(dir, "settings.json"), "every project"
	}

	switch name {
	case "install":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return err
		}
		if filepath.Base(exe) != "guardrope" {
			return errors.New("the program must be named guardrope, so that uninstall can recognise its hooks")
		}
		if home, _ := os.UserHomeDir(); !flag("--global") && (project == home || project == "/") {
			return fmt.Errorf("%s is not a project. Go to your project's folder first, then run guardrope install", project)
		}
		if err := exec.Command("git", "--version").Run(); err != nil {
			return errors.New("Guardrope needs Git, and `git --version` doesn't work here. Nothing was changed")
		}
		if err := install.Install(st.Dir(), settings, exe, claude.Events); err != nil {
			return err
		}
		fmt.Printf("Guardrope now watches %s.\nHooks added to %s\n", where, settings)
	case "uninstall":
		found, exact, err := install.Uninstall(st.Dir(), settings)
		if err != nil {
			return err
		}
		switch {
		case !found:
			fmt.Println("Nothing to remove from", settings)
		case exact:
			fmt.Println("Removed. The settings are exactly as they were before installation.")
		default:
			fmt.Println("Removed Guardrope's hooks. The file had changed since installation, so your later edits were kept.")
		}
	case "status":
		if n := install.Installed(settings); n >= len(claude.Events) {
			fmt.Println("Installed for", where)
		} else {
			fmt.Printf("Not installed for %s (%d of %d hooks found in %s)\n", where, n, len(claude.Events), settings)
		}
	case "report":
		trips, err := st.Trips()
		if err != nil {
			return err
		}
		shown := 0
		for _, e := range trips {
			if !flag("--all") && !samePath(e.Project, project) {
				continue
			}
			shown++
			state := ""
			if a := st.Allowed(e.Session); a[e.Trip.ID] {
				state = "  [allowed]"
			}
			fmt.Printf("%s  %s  %s%s\n    %s\n    Blocked: %s\n", e.Time.Local().Format("2006-01-02 15:04"), e.Trip.ID, e.Trip.Kind, state, e.Trip.Reason, e.Label)
		}
		if shown == 0 {
			fmt.Println("No trips recorded.")
		}
	case "allow":
		if len(args) != 1 {
			return errors.New("usage: guardrope allow <id>")
		}
		trips, err := st.Trips()
		if err != nil {
			return err
		}
		for _, e := range trips {
			if e.Trip.ID != args[0] {
				continue
			}
			if e.Trip.Key == "guardrope-command" {
				return errors.New("this trip protects Guardrope itself and can't be allowed")
			}
			if err := st.Allow(e.Session, e.Trip.Key, e.Trip.ID); err != nil {
				return err
			}
			fmt.Println("Allowed for that session:", e.Label)
			return nil
		}
		return fmt.Errorf("no trip with id %s", args[0])
	case "version", "--version":
		if b, ok := debug.ReadBuildInfo(); ok && version == "dev" && strings.HasPrefix(b.Main.Version, "v") {
			version = b.Main.Version // built by "go install"
		}
		fmt.Println("guardrope", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		return fmt.Errorf("unknown command %q\n\n%s", name, usage)
	}
	return nil
}

// samePath compares folders after following symlinks, such as /tmp on macOS.
func samePath(a, b string) bool {
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return a == b
}

// projectRoot is the nearest folder holding .git or .claude, else the current one.
func projectRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	for d := cwd; d != filepath.Dir(d) && d != home; d = filepath.Dir(d) {
		for _, m := range []string{".git", ".claude"} {
			if _, err := os.Stat(filepath.Join(d, m)); err == nil {
				return d, nil
			}
		}
	}
	return cwd, nil
}
