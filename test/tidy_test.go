package test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// age makes everything recorded so far look older than it is.
func (r *run) age(by time.Duration) {
	r.t.Helper()
	logs, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*", "log.jsonl"))
	if len(logs) != 1 {
		r.t.Fatalf("%d snapshot logs, want 1", len(logs))
	}
	b, _ := os.ReadFile(logs[0])
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			r.t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339Nano, e["t"].(string))
		if err != nil {
			r.t.Fatal(err)
		}
		e["t"] = at.Add(-by).Format(time.RFC3339Nano)
		b, _ := json.Marshal(e)
		out = append(out, string(b))
	}
	os.WriteFile(logs[0], []byte(strings.Join(out, "\n")+"\n"), 0o600)
	filepath.WalkDir(filepath.Dir(logs[0]), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(p) != "index" {
			at := time.Now().Add(-by)
			os.Chtimes(p, at, at)
		}
		return nil
	})
}

func (r *run) objects() int {
	n := 0
	filepath.WalkDir(filepath.Join(r.home, "snapshots"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && len(filepath.Base(p)) == 38 {
			n++
		}
		return nil
	})
	return n
}

const day = 24 * time.Hour

func TestTidyRemovesOldTasksAndKeepsRecentOnes(t *testing.T) {
	r := repo(t)
	r.prompt("old task")
	r.agentEdit("old.txt", "only ever seen in the old task\n")
	r.agentShell("rm old.txt")
	r.age(8 * day)
	r.put("draft.txt", "uncommitted, before the new task\n")
	r.prompt("new task")
	r.agentEdit("draft.txt", "changed by the agent\n")
	r.agentEdit("good.txt", "good\n")
	r.testsPass()
	r.put("mine.txt", "by hand\n")
	r.agentShell("rm good.txt && echo broken > a.txt")
	r.age(day) // so that nothing we keep is spared just for being fresh

	before := r.objects()
	r.cli("tidy")
	if after := r.objects(); after >= before {
		t.Errorf("%d stored files before cleanup, %d after", before, after)
	}
	if out := r.cli("snapshots"); strings.Count(out, "start of a task") != 1 {
		t.Errorf("want only the new task:\n%s", out)
	}
	broken := r.state()
	r.cli("rewind", "--yes")
	r.want("good.txt", "good\n")
	r.want("a.txt", ten)
	r.want("mine.txt", "by hand\n")
	r.cli("rewind", "--undo", "--yes")
	same(t, r.state(), broken, "after undo")

	r.agentEdit("later.txt", "recording still works\n")
	r.cli("rewind", "--start", "--yes")
	r.gone("later.txt")
	r.want("draft.txt", "uncommitted, before the new task\n")
	r.want("mine.txt", "by hand\n")
}

func TestTidyKeepsTheLastTaskHoweverOld(t *testing.T) {
	r := repo(t)
	r.prompt("task")
	r.testsPass()
	r.agentShell("rm -r dir")
	r.age(20 * day)
	r.cli("tidy")
	r.cli("rewind", "--yes")
	r.want("dir/c.txt", "c\n")
}

func TestTidyLeavesRecentTasksAlone(t *testing.T) {
	r := repo(t)
	r.prompt("one")
	r.agentEdit("x.txt", "x\n")
	r.age(6 * day)
	r.prompt("two")
	r.agentEdit("x.txt", "y\n")
	before := r.cli("snapshots")
	r.cli("tidy")
	if after := r.cli("snapshots"); after != before {
		t.Errorf("changed:\n%s\nto:\n%s", before, after)
	}
}

func TestTidyForgetsIdleProjects(t *testing.T) {
	r := repo(t)
	r.prompt("task")
	r.agentEdit("x.txt", "x\n")
	r.age(31 * day)
	r.cli("tidy")
	if d, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*")); len(d) != 0 {
		t.Errorf("left behind: %v", d)
	}
	r.want("x.txt", "x\n") // the project itself is never touched
	r.prompt("back again")
	r.agentEdit("x.txt", "z\n")
	r.cli("rewind", "--start", "--yes")
	r.want("x.txt", "x\n")
}

func TestPromptStartsCleanupOnceADay(t *testing.T) {
	r := repo(t)
	r.prompt("old")
	r.agentEdit("x.txt", "x\n")
	r.age(8 * day)
	r.prompt("new") // marked as tidied today, so nothing happens
	time.Sleep(300 * time.Millisecond)
	if out := r.cli("snapshots"); strings.Count(out, "start of a task") != 2 {
		t.Fatalf("cleaned up too early:\n%s", out)
	}
	os.Remove(filepath.Join(r.home, "tidied"))
	r.prompt("newer")
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out := r.cli("snapshots")
		if strings.Count(out, "start of a task") == 2 && len(out) > 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no cleanup:\n%s", out)
		}
	}
}
