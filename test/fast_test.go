package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// halfSnapshot does what a hook has done when it is killed before it could
// record anything: only the index knows about the file.
func (r *run) halfSnapshot(f string) {
	r.t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*", "git"))
	c := exec.Command("git", "update-index", "--add", f)
	c.Dir, c.Env = r.project, append(os.Environ(), "GIT_DIR="+dirs[0], "GIT_WORK_TREE="+r.project)
	if out, err := c.CombinedOutput(); err != nil {
		r.t.Fatal(err, string(out))
	}
}

// The same, during an edit: the other file must still be noticed.
func TestAnEditDoesNotHideAnotherChange(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.does("Write", map[string]any{"file_path": r.path("a.txt"), "content": "agent\n"}, "", func() {
		r.put("a.txt", "agent\n")
		r.put("b.txt", "by hand\n")
		r.halfSnapshot("b.txt")
	})
	if out := r.cli("rewind", "--start", "--dry-run"); !strings.Contains(out, "b.txt") {
		t.Errorf("the preview doesn't mention b.txt:\n%s", out)
	}
	r.cli("rewind", "--start", "--yes")
	r.want("a.txt", ten)
	r.want("b.txt", "by hand\n")
}

// A hook killed halfway leaves our index newer than the last snapshot. The next
// one must not take that snapshot for the current state.
func TestAHalfFinishedSnapshotIsNotReused(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.agentEdit("a.txt", "agent\n")
	r.testsPass()
	r.put("b.txt", "by hand\n")
	r.halfSnapshot("b.txt")
	r.agentShell("echo broken > a.txt")
	r.cli("rewind", "--yes")
	r.want("a.txt", "agent\n")
	r.want("b.txt", "by hand\n")
}

func TestEditThatChangesNothing(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.agentEdit("a.txt", ten)
	r.agentEdit("new.txt", "x\n")
	r.agentEdit("new.txt", "x\n")
	r.put("b.txt", "by hand\n")
	r.cli("rewind", "--start", "--yes")
	r.want("a.txt", ten)
	r.gone("new.txt")
	r.want("b.txt", "by hand\n")
}

// The project's root is found without asking git, so check where that differs.
func TestProjectRoots(t *testing.T) {
	work := func(r *run) {
		r.t.Helper()
		r.prompt("go")
		r.agentEdit("sub/x.txt", "agent\n")
		r.agentShell("rm a.txt")
		if d, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*")); len(d) != 1 {
			r.t.Errorf("%d stores, want 1", len(d))
		}
		r.cli("rewind", "--start", "--yes")
		r.want("a.txt", ten)
		r.gone("sub/x.txt")
	}
	t.Run("subfolder", func(t *testing.T) {
		r := repo(t)
		top := r.project
		r.prompt("from the top")
		r.project = filepath.Join(top, "dir")
		r.agentShell("rm ../a.txt c.txt") // recorded in the same store
		r.project = top
		r.cli("rewind", "--start", "--yes")
		r.want("a.txt", ten)
		r.want("dir/c.txt", "c\n")
	})
	t.Run("linked worktree", func(t *testing.T) {
		r := repo(t)
		w := filepath.Join(t.TempDir(), "w")
		r.git("worktree", "add", "-q", w)
		r.project = w
		work(r)
	})
	t.Run("files kept elsewhere", func(t *testing.T) {
		r := repo(t)
		gitdir := filepath.Join(t.TempDir(), ".git")
		if err := os.Rename(r.path(".git"), gitdir); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(r.path(".git"), []byte("gitdir: "+gitdir+"\n"), 0o644)
		r.git("config", "core.worktree", r.project)
		work(r)
	})
	t.Run("empty .git folder", func(t *testing.T) {
		r := repo(t)
		top := r.project
		os.MkdirAll(filepath.Join(top, "dir", ".git"), 0o755) // not a repository, so the one above counts
		r.project = filepath.Join(top, "dir")
		r.prompt("go")
		r.agentShell("rm ../a.txt")
		r.project = top
		r.cli("rewind", "--start", "--yes")
		r.want("a.txt", ten)
	})
}

// The hook that starts the first snapshot in the background still holds the lock
// at that moment. The background process must wait for it, not give up.
func TestFirstSnapshotWaitsForTheHookThatStartedIt(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.settle()
	dirs, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*"))
	os.Remove(filepath.Join(dirs[0], "ready"))
	f, err := os.OpenFile(filepath.Join(dirs[0], "lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { f.Close() })
	r.cli("prepare", r.project)
	if _, err := os.Stat(filepath.Join(dirs[0], "ready")); err != nil {
		t.Error("nobody took the first snapshot")
	}
}
