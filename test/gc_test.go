package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The store borrows objects from the project's repository. These tests delete
// them there, as "git gc --prune=now" does.

func TestRecordingSurvivesGitGC(t *testing.T) {
	r := repo(t)
	r.put("big.txt", "staged once, so the project's repository holds it\n")
	r.git("add", "big.txt")
	r.prompt("one") // the store sees it there and does not copy it
	r.git("rm", "-q", "--cached", "big.txt")
	r.git("reflog", "expire", "--expire=now", "--all")
	r.git("gc", "-q", "--prune=now")

	r.prompt("two")
	r.agentEdit("new.txt", "x\n")
	r.testsPass()
	r.agentShell("rm big.txt && echo broken > a.txt")
	r.cli("rewind", "--yes")
	r.want("big.txt", "staged once, so the project's repository holds it\n")
	r.want("a.txt", ten)
	r.want("new.txt", "x\n")
	if e, _ := filepath.Glob(filepath.Join(r.home, "errors", "*")); len(e) > 0 {
		b, _ := os.ReadFile(e[0])
		t.Errorf("internal errors: %s", b)
	}
}

func TestRecordingSurvivesAPrunedCommit(t *testing.T) {
	r := repo(t)
	r.put("dir/c.txt", "committed, then thrown away\n")
	r.git("commit", "-qam", "gone soon")
	r.prompt("one")
	r.git("reset", "-q", "--soft", "HEAD~1")
	r.git("reset", "-q")
	r.git("reflog", "expire", "--expire=now", "--all")
	r.git("gc", "-q", "--prune=now")

	r.prompt("two")
	r.put("mine.txt", "by hand\n")
	r.agentShell("rm -r dir")
	r.cli("rewind", "--start", "--yes")
	r.want("dir/c.txt", "committed, then thrown away\n")
	r.want("mine.txt", "by hand\n")
}

func TestRewindToALostSnapshotChangesNothing(t *testing.T) {
	r := repo(t)
	r.put("dir/c.txt", "committed, then thrown away\n")
	r.git("commit", "-qam", "gone soon")
	r.prompt("one")
	id := strings.Fields(r.cli("snapshots"))[0]
	r.agentShell("echo new > dir/c.txt && rm b.txt")
	r.git("reset", "-q", "--soft", "HEAD~1")
	r.git("reset", "-q")
	r.git("reflog", "expire", "--expire=now", "--all")
	r.git("gc", "-q", "--prune=now")
	before := r.state()
	if out, err := r.try("rewind", "--to", id, "--yes"); err == nil {
		t.Errorf("claimed to work:\n%s", out)
	}
	same(t, r.state(), before, "after a refused rewind")
}
