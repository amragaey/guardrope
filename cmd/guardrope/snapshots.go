package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/amragaey/guardrope/internal/core"
	"github.com/amragaey/guardrope/internal/rewind"
	"github.com/amragaey/guardrope/internal/snap"
	"github.com/amragaey/guardrope/internal/store"
	"github.com/amragaey/guardrope/internal/text"
)

// Time limits. A missed snapshot is recorded as a gap, never guessed at.
var (
	callLimit   = patience * time.Second             // usually under a tenth of that; slow machines need more
	promptLimit = patience * 1500 * time.Millisecond // once per message, and usually far less
)

// patience stretches the limits when our own tests run on a slow machine.
var patience = func() time.Duration {
	if os.Getenv("GUARDROPE_TEST_PATIENT") != "" {
		return 5
	}
	return 1
}()

// record keeps the timeline of the project's files. It reports whether files
// changed between the agent's calls. Problems here never affect the agent.
func record(st *store.Store, in core.Input) (outside bool) {
	e := snap.Entry{Session: in.Session, Agent: in.Agent, Call: in.Call, Tool: in.Tool, Command: text.Short(in.Command, 2000), File: in.File, Script: in.Command,
		Failed: in.Failed && in.Tool == "edit"}
	limit := callLimit
	switch in.Kind {
	case "prompt":
		e.Kind, limit = "start", promptLimit
	case "batch":
		e.Kind = "batch"
	case "before", "after":
		if in.Tool == "note" || in.Tool == "other" || (in.Tool == "shell" && text.ReadOnly(in.Command)) {
			return false
		}
		e.Kind = map[string]string{"before": "open", "after": "close"}[in.Kind]
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	s, err := snap.For(ctx, st.Dir(), in.Project)
	if err != nil {
		return false // no project folder, or one too broad to record
	}
	fail := func(err error) {
		if errors.Is(err, snap.ErrNotReady) || !s.Ready() {
			prepareLater(in.Project)
			return
		}
		kind := e.Kind
		e.Kind, e.Tree, e.Who, e.Good = "gap", "", nil, ""
		e.Note = err.Error()
		_, _ = s.Record(e)
		if kind == "open" || kind == "close" { // the call itself still needs its beginning and end
			e.Kind, e.Note = kind, ""
			_, _ = s.Record(e)
		}
	}
	unlock, err := s.Lock(limit)
	if err != nil {
		if s.Ready() {
			fail(err)
		}
		return false
	}
	defer unlock()
	if err := s.Prepare(ctx, true); err != nil {
		fail(err)
		return false
	}
	if in.Kind == "batch" {
		_, _ = s.Record(e)
		return false
	}
	if in.Kind == "after" && !in.Ignore && !in.Failed && in.Tool == "shell" {
		markGood(s, &e, in)
	}
	taken, _, err := s.Take(ctx, e)
	if err != nil {
		fail(err)
		return false
	}
	return in.Kind == "before" && len(taken.Who[snap.You]) > 0
}

// markGood notes that the tests passed on the files as they were when the
// command started, unless fewer tests ran than before.
func markGood(s *snap.Store, e *snap.Entry, in core.Input) {
	n := text.Passed(in.Command, in.Output)
	if n == 0 {
		return
	}
	log, err := s.Log()
	if err != nil {
		return
	}
	check, _ := text.Check(in.Command)
	tree, most := "", 0
	for _, x := range log {
		if x.Kind == "start" && x.Session == in.Session {
			most = 0 // compare within one task: the developer may remove tests on purpose
		}
		if x.Check == check && x.Passed > most {
			most = x.Passed
		}
		if x.Kind == "open" && x.Session == in.Session && x.Call == in.Call {
			tree = x.Tree
		}
	}
	e.Check, e.Passed, e.Note = check, n, text.Short(in.Command, 80)
	if n >= most {
		e.Good = tree
	}
}

// prepareLater takes the first snapshot in the background, for projects where
// every file has to be read once.
func prepareLater(project string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	background(exe, "prepare", project)
}

// background starts a command that outlives the hook.
func background(exe string, args ...string) {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	_ = c.Start() // no pipes are attached, so the hook does not wait for it
}

func prepareCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: guardrope prepare <folder>")
	}
	st, err := store.Open()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s, err := snap.For(ctx, st.Dir(), args[0])
	if err != nil {
		return err
	}
	unlock, err := s.Lock(3 * time.Second) // the hook that started this holds the lock for up to 2
	if err != nil {
		return nil // already being prepared
	}
	defer unlock()
	if s.Ready() {
		return nil
	}
	if err := s.Prepare(ctx, false); err != nil {
		st.LogError("prepare", err)
		return err
	}
	_, _, err = s.Take(ctx, snap.Entry{Kind: "start", Note: "first snapshot"})
	return err
}

// tidyLater removes old snapshots, at most once a day.
func tidyLater(home string) {
	if !snap.TidyDue(home) {
		return
	}
	if exe, err := os.Executable(); err == nil {
		background(exe, "tidy")
	}
}

func tidyCommand() error {
	st, err := store.Open()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := snap.TidyAll(ctx, st.Dir()); err != nil {
		st.LogError("tidy", err)
		return err
	}
	return nil
}

func openSnapshots(ctx context.Context) (*snap.Store, func(), error) {
	st, err := store.Open()
	if err != nil {
		return nil, nil, err
	}
	project, err := projectRoot()
	if err != nil {
		return nil, nil, err
	}
	s, err := snap.For(ctx, st.Dir(), project)
	if err != nil {
		return nil, nil, err
	}
	if !s.Ready() {
		return nil, nil, errors.New("no snapshots have been taken here yet")
	}
	unlock, err := s.Lock(10 * time.Second)
	return s, unlock, err
}

func snapshotsCommand() error {
	ctx := context.Background()
	s, unlock, err := openSnapshots(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	log, err := s.Log()
	if err != nil {
		return err
	}
	n := 0
	for i := len(log) - 1; i >= 0 && n < 20; i-- {
		e, what := log[i], ""
		switch {
		case e.Good != "":
			what = fmt.Sprintf("good: %d passing in `%s`", e.Passed, e.Note)
		case e.Kind == "start" && e.Tree != "":
			what = "start of a task"
		default:
			continue
		}
		n++
		fmt.Printf("%s  %s  %s\n", e.ID, e.Time.Local().Format("2006-01-02 15:04:05"), what)
	}
	if n == 0 {
		fmt.Println("No points to return to yet.")
	}
	return nil
}

func rewindCommand(args []string) error {
	f := flag.NewFlagSet("rewind", flag.ContinueOnError)
	start, undo := f.Bool("start", false, ""), f.Bool("undo", false, "")
	dry, yes, unclear := f.Bool("dry-run", false, ""), f.Bool("yes", false, ""), f.Bool("include-unclear", false, "")
	to := f.String("to", "", "")
	f.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	ctx := context.Background()
	s, unlock, err := openSnapshots(ctx)
	if err != nil {
		return err
	}
	held := true
	release := func() {
		if held {
			unlock()
			held = false
		}
	}
	defer release()

	// The safety snapshot. Without it, nothing is touched.
	now, log, err := s.Take(ctx, snap.Entry{Kind: "now"})
	if err != nil {
		return fmt.Errorf("could not save the current state first, so nothing was changed: %w", err)
	}
	target, err := rewind.Find(log, *to, *start, *undo)
	if err != nil {
		return err
	}
	plan, err := rewind.Plan(ctx, s, target, now.Tree, *unclear)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	fmt.Printf("Going back to %s.\n", target.Label)
	if target.Tasks > 0 {
		fmt.Printf("This also undoes the agent's work on your %d message(s) since then. To undo only the last one: guardrope rewind --start\n", target.Tasks)
	}
	fmt.Println()
	writes := 0
	for _, a := range plan {
		if a.Changes() {
			writes++
		}
	}
	fmt.Print(rewind.Preview(plan))
	if len(now.Skipped) > 0 {
		fmt.Printf("Not covered by snapshots (nested repositories, files over 50 MB): %s\n", strings.Join(now.Skipped, ", "))
	}
	fmt.Println("Ignored files, commits, branches and staged changes are never touched.")
	if writes == 0 {
		fmt.Println("\nThere is nothing to restore.")
		return nil
	}
	if snap.Busy(log) {
		fmt.Println("\nWarning: an agent seems to be working here right now.")
	}
	if *dry {
		return nil
	}
	if !*yes {
		release() // hooks must be able to record while we wait for an answer
		fmt.Printf("\nChange %d file(s)? [y/N] ", writes)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Println("Nothing was changed.")
			return nil
		}
	}
	if !held {
		if unlock, err = s.Lock(10 * time.Second); err != nil {
			return fmt.Errorf("nothing was changed: %w", err)
		}
		held = true
	}
	done, skipped := rewind.Apply(s.Root, plan)
	if len(done) > 0 {
		if _, _, err := s.Take(ctx, snap.Entry{Kind: snap.Rewound, From: now.Tree}, done...); err != nil {
			return fmt.Errorf("the files were restored, but the undo point could not be saved: %w", err)
		}
	}
	fmt.Printf("\nChanged %d file(s). To undo: guardrope rewind --undo\n", len(done))
	if len(skipped) > 0 {
		var names []string
		for p := range skipped {
			names = append(names, p)
		}
		sort.Strings(names)
		fmt.Println("Left alone:")
		for _, p := range names {
			fmt.Printf("  %s: %v\n", p, skipped[p])
		}
	}
	return nil
}
