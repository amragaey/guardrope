package test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const passing = "✔ adds\nℹ tests 5\nℹ pass 5\nℹ fail 0"

func (r *run) path(f string) string { return filepath.Join(r.project, f) }

func (r *run) put(f, content string) {
	r.t.Helper()
	os.MkdirAll(filepath.Dir(r.path(f)), 0o755)
	if err := os.WriteFile(r.path(f), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *run) want(f, content string) {
	r.t.Helper()
	b, err := os.ReadFile(r.path(f))
	if err != nil {
		r.t.Errorf("%s: %v", f, err)
	} else if string(b) != content {
		r.t.Errorf("%s is %q, want %q", f, b, content)
	}
}

func (r *run) gone(f string) {
	r.t.Helper()
	if _, err := os.Lstat(r.path(f)); err == nil {
		r.t.Errorf("%s should not exist", f)
	}
}

func (r *run) git(args ...string) string {
	r.t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	c.Dir = r.project
	out, err := c.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

// does runs one tool call that really changes files.
func (r *run) does(name string, input map[string]any, out string, change func()) {
	r.t.Helper()
	m := tool(name, input)
	m["tool_use_id"] = fmt.Sprint("toolu_", r.agent, time.Now().UnixNano())
	r.quiet(r.send("PreToolUse", m))
	if change != nil {
		change()
	}
	m["tool_response"] = map[string]any{"stdout": out, "stderr": "", "interrupted": false}
	r.send("PostToolUse", m)
}

func (r *run) agentEdit(f, content string) {
	r.t.Helper()
	r.does("Write", map[string]any{"file_path": r.path(f), "content": content}, "", func() { r.put(f, content) })
}

func (r *run) agentShell(cmd string) {
	r.t.Helper()
	r.does("Bash", map[string]any{"command": cmd}, "", func() {
		c := exec.Command("sh", "-c", cmd)
		c.Dir = r.project
		if out, err := c.CombinedOutput(); err != nil {
			r.t.Fatalf("%s: %v %s", cmd, err, out)
		}
	})
}

func (r *run) testsPass() {
	r.t.Helper()
	r.does("Bash", map[string]any{"command": "npm test 2>&1 | tail -20"}, passing, nil)
}

const ten = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"

func repo(t *testing.T) *run {
	t.Parallel()
	r := newRun(t)
	r.git("init", "-q")
	r.put("a.txt", ten)
	r.put("b.txt", "b\n")
	r.put("dir/c.txt", "c\n")
	r.put(".gitignore", "ignored/\n.env\n")
	r.git("add", ".")
	r.git("commit", "-qm", "init")
	return r
}

// state reads every file outside .git.
func (r *run) state() map[string]string {
	m := map[string]string{}
	filepath.WalkDir(r.project, func(p string, d fs.DirEntry, err error) error {
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			st, _ := os.Stat(p)
			rel, _ := filepath.Rel(r.project, p)
			m[rel] = fmt.Sprintf("%o ", st.Mode().Perm()) + string(b)
		}
		return nil
	})
	return m
}

func same(t *testing.T, got, want map[string]string, when string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s is %q, want %q", when, k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: %s should not exist", when, k)
		}
	}
}

func TestRewindRestoresAgentChangesAndKeepsYours(t *testing.T) {
	r := repo(t)
	r.put("before.txt", "uncommitted work from before the task\n")
	r.put("staged.txt", "staged\n")
	r.git("add", "staged.txt")
	r.put(".env", "SECRET=1")
	r.prompt("go")
	r.agentEdit("good.txt", "made before the tests passed\n")
	r.testsPass()
	index, _ := os.ReadFile(r.path(".git/index"))
	head := r.git("rev-parse", "HEAD")

	r.agentEdit("b.txt", "agent edit\n")
	r.agentShell("sed -i.bak s/c/AGENT/ dir/c.txt && rm dir/c.txt.bak && echo new > made.txt && rm a.txt")
	r.put("mine.txt", "written by hand mid-run\n")
	r.put(".env", "SECRET=2")
	r.agentEdit("deep/new/file.txt", "x")
	before := r.state()

	if out := r.cli("rewind", "--dry-run"); !strings.Contains(out, "5 passing") || !strings.Contains(out, "mine.txt") {
		t.Errorf("preview: %s", out)
	}
	same(t, r.state(), before, "after a dry run")
	r.cli("rewind", "--yes")

	r.want("a.txt", ten)
	r.want("b.txt", "b\n")
	r.want("dir/c.txt", "c\n")
	r.want("good.txt", "made before the tests passed\n")
	r.want("before.txt", "uncommitted work from before the task\n")
	r.want("staged.txt", "staged\n")
	r.want("mine.txt", "written by hand mid-run\n")
	r.want(".env", "SECRET=2")
	r.gone("made.txt")
	r.gone("deep")
	if now, _ := os.ReadFile(r.path(".git/index")); !bytes.Equal(now, index) || r.git("rev-parse", "HEAD") != head {
		t.Error("the staging area or HEAD changed")
	}

	r.cli("rewind", "--undo", "--yes")
	same(t, r.state(), before, "after undo")
	r.cli("rewind", "--undo", "--yes") // undoing the undo
	r.want("b.txt", "b\n")
	r.want("mine.txt", "written by hand mid-run\n")
}

func TestRewindSeparatesYourLinesFromTheAgents(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentEdit("a.txt", strings.Replace(ten, "2\n", "AGENT\n", 1))
	r.put("a.txt", strings.Replace(strings.Replace(ten, "2\n", "AGENT\n", 1), "9\n", "HAND\n", 1))
	r.agentShell("echo tail >> a.txt")
	r.cli("rewind", "--yes")
	r.want("a.txt", strings.Replace(ten, "9\n", "HAND\n", 1))
}

func TestRewindKeepsTheCurrentFileOnConflict(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentEdit("b.txt", "agent\n")
	r.put("b.txt", "agent, then improved by hand\n")
	out := r.cli("rewind", "--yes")
	r.want("b.txt", "agent, then improved by hand\n")
	if !strings.Contains(out, "same lines") {
		t.Errorf("the conflict must be reported: %s", out)
	}
}

func TestRewindKeepsHandEditsToAgentFiles(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentEdit("new.txt", "agent\n")
	r.put("new.txt", "agent\nhand\n")
	r.agentShell("rm b.txt")
	r.put("b.txt", "I recreated this\n")
	r.cli("rewind", "--yes")
	r.want("new.txt", "agent\nhand\n")
	r.want("b.txt", "I recreated this\n")
}

func TestUndoKeepsWorkDoneAfterTheRewind(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentEdit("a.txt", strings.Replace(ten, "2\n", "AGENT\n", 1))
	r.cli("rewind", "--yes")
	r.put("a.txt", strings.Replace(ten, "9\n", "HAND\n", 1))
	r.put("later.txt", "later\n")
	r.cli("rewind", "--undo", "--yes")
	r.want("a.txt", strings.Replace(strings.Replace(ten, "2\n", "AGENT\n", 1), "9\n", "HAND\n", 1))
	r.want("later.txt", "later\n")
}

func TestWhatCountsAsGood(t *testing.T) {
	cases := []struct{ name, cmd, out, want string }{
		{"node", "npm test", passing, "good"},
		{"jest", "npx jest", "Test Suites: 2 passed, 2 total\nTests:       7 passed, 7 total", "7 passing"},
		{"pytest", "pytest -q", "12 passed in 0.31s", "12 passing"},
		{"go", "go test ./...", "ok  \tx/a\t0.2s\nok  \tx/b\t(cached)", "2 passing"},
		{"failures", "npm test", "ℹ pass 4\nℹ fail 1", ""},
		{"cut short", "npm test | head -3", "> x@1.0.0 test\n> node --test", ""},
		{"build only", "npm run build", "5 passed", ""},
		{"not a test", "cat results.txt", "5 passed", ""},
		{"nothing ran", "pytest", "no tests ran in 0.01s", ""},
		{"zero", "npm test", "ℹ pass 0\nℹ fail 0", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := repo(t)
			r.prompt("go")
			r.does("Bash", map[string]any{"command": c.cmd}, c.out, nil)
			out := r.cli("snapshots")
			if c.want == "" && strings.Contains(out, "good") || !strings.Contains(out, c.want) {
				t.Errorf("want %q, got: %s", c.want, out)
			}
		})
	}
	t.Run("fewer tests than before", func(t *testing.T) {
		r := repo(t)
		r.prompt("go")
		r.testsPass()
		r.agentEdit("b.txt", "deleted a test")
		r.does("Bash", map[string]any{"command": "npm test"}, "ℹ pass 4\nℹ fail 0", nil)
		if n := strings.Count(r.cli("snapshots"), "good"); n != 1 {
			t.Errorf("%d good points, want 1", n)
		}
	})
}

func TestRewindWithoutPassingTestsOffersTheTaskStart(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.agentEdit("b.txt", "agent\n")
	if out := r.cli("rewind", "--yes"); !strings.Contains(out, "not known to be good") {
		t.Errorf("the label must be honest: %s", out)
	}
	r.want("b.txt", "b\n")
}

func TestMissedSnapshotMeansUnclear(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	locks, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*", "lock"))
	f, err := os.OpenFile(locks[0], os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	r.agentEdit("b.txt", "agent\n")
	f.Close()
	r.put("mine.txt", "hand\n")
	out := r.cli("rewind", "--yes")
	if !strings.Contains(out, "can't tell") {
		t.Errorf("got: %s", out)
	}
	r.want("b.txt", "agent\n")
	r.want("mine.txt", "hand\n")
}

func TestHandEditDuringALongCommandIsNotReverted(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.does("Bash", map[string]any{"command": "npm run format"}, "", func() {
		r.put("mine.txt", "saved while the command ran\n")
		time.Sleep(2100 * time.Millisecond)
	})
	r.agentEdit("b.txt", "agent\n")
	r.cli("rewind", "--yes")
	r.want("mine.txt", "saved while the command ran\n")
	r.want("b.txt", "b\n")
}

func TestHandEditDuringAnAgentEditIsYours(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.does("Write", map[string]any{"file_path": r.path("b.txt")}, "", func() {
		r.put("b.txt", "agent\n")
		r.put("mine.txt", "saved at the same moment\n")
	})
	r.does("Write", map[string]any{"file_path": filepath.Join(t.TempDir(), "elsewhere.txt")}, "", nil)
	r.cli("rewind", "--yes")
	r.want("b.txt", "b\n")
	r.want("mine.txt", "saved at the same moment\n")
}

func TestFileChangedAfterThePreviewIsSkipped(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentEdit("b.txt", "agent\n")
	r.agentEdit("dir/c.txt", "agent\n")
	c := exec.Command(bin, "rewind")
	c.Dir, c.Env = r.project, append(os.Environ(), "GUARDROPE_HOME="+r.home)
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	buf := make([]byte, 1)
	for !strings.Contains(got.String(), "[y/N]") {
		if _, err := out.Read(buf); err != nil {
			t.Fatal(err, got.String())
		}
		got.Write(buf)
	}
	r.put("b.txt", "typed while the question was open\n")
	io.WriteString(in, "y\n")
	rest, _ := io.ReadAll(out)
	c.Wait()
	r.want("b.txt", "typed while the question was open\n")
	r.want("dir/c.txt", "c\n")
	if !strings.Contains(string(rest), "after the preview") {
		t.Errorf("got: %s", rest)
	}
}

func TestAnsweringNoChangesNothing(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.agentEdit("b.txt", "agent\n")
	r.cli("rewind") // empty input is a no
	r.want("b.txt", "agent\n")
}

func TestExactBytesAndUnusualFiles(t *testing.T) {
	r := repo(t)
	r.put(".gitattributes", "*.crlf text eol=crlf\n*.big filter=fake\n")
	r.git("config", "filter.fake.clean", "echo POINTER")
	r.git("config", "filter.fake.smudge", "cat")
	r.put("w.crlf", "one\r\ntwo\r\n")
	r.put("x.big", "real content\n")
	r.put("sp ace \"q\"\nünï.txt", "odd\n")
	r.put("run.sh", "#!/bin/sh\n")
	os.Chmod(r.path("run.sh"), 0o755)
	os.Symlink("b.txt", r.path("link"))
	r.put("bin.dat", "\x00\x01\xff\x00")
	r.git("add", ".")
	r.git("commit", "-qm", "odd files")
	want := r.state()
	r.prompt("go")
	r.testsPass()
	r.agentShell("rm -f w.crlf x.big bin.dat link run.sh sp*; ln -s dir/c.txt link; echo z > run.sh")
	r.cli("rewind", "--yes")
	same(t, r.state(), want, "after rewind")
	if l, _ := os.Readlink(r.path("link")); l != "b.txt" {
		t.Errorf("link points to %q", l)
	}
}

func TestFolderWithoutGit(t *testing.T) {
	t.Parallel()
	r := newRun(t)
	r.put("a.txt", "a\n")
	r.put("node_modules/x.js", "x")
	r.prompt("go")
	r.settle()
	r.prompt("go on")
	r.testsPass()
	r.agentEdit("a.txt", "agent\n")
	r.put("mine.txt", "hand\n")
	r.cli("rewind", "--yes")
	r.want("a.txt", "a\n")
	r.want("mine.txt", "hand\n")
	r.gone(".git")
}

func TestRewindDoesNotFollowASymlinkedFolder(t *testing.T) {
	r := repo(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "c.txt"), []byte("outside"), 0o644)
	r.prompt("go")
	r.testsPass()
	r.agentShell("rm -r dir && ln -s " + outside + " dir")
	r.cli("rewind", "--yes")
	if b, _ := os.ReadFile(filepath.Join(outside, "c.txt")); string(b) != "outside" {
		t.Error("a file outside the project was changed")
	}
	r.want("dir/c.txt", "c\n")
}

func TestCommitsMadeByTheAgentAreKept(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.testsPass()
	r.agentShell("echo agent > b.txt && git add b.txt && git -c user.name=t -c user.email=t@example.invalid commit -qm agent")
	head := r.git("rev-parse", "HEAD")
	r.cli("rewind", "--yes")
	r.want("b.txt", "b\n")
	if r.git("rev-parse", "HEAD") != head {
		t.Error("HEAD moved")
	}
}

func TestHandFixLetsTheAgentRetry(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, failing))
	}
	r.put("a.txt", "fixed by hand\n")
	r.quiet(r.bash("npm test", 1, failing))
}

// Random runs: whatever the mix of agent and hand edits, a rewind must keep
// every line typed by hand, and undoing it must bring back the exact state.
func TestRandomRunsNeverLoseHandEdits(t *testing.T) {
	runs := int64(24)
	if v := os.Getenv("GUARDROPE_RANDOM_RUNS"); v != "" {
		fmt.Sscan(v, &runs)
	}
	for seed := int64(0); seed < runs; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := repo(t)
			rnd := rand.New(rand.NewSource(seed))
			files := []string{"a.txt", "b.txt", "dir/c.txt", "new1.txt", "dir/new2.txt"}
			hand := map[string]string{} // line -> file
			r.prompt("go")
			r.testsPass()
			for i := 0; i < 9; i++ {
				f := files[rnd.Intn(len(files))]
				b, _ := os.ReadFile(r.path(f))
				lines := strings.SplitAfter(string(b), "\n")
				at := rnd.Intn(len(lines))
				insert := func(l string) string { return strings.Join(lines[:at], "") + l + strings.Join(lines[at:], "") }
				switch rnd.Intn(5) {
				case 0, 1:
					l := fmt.Sprintf("hand %d\n", i)
					r.put(f, insert(l))
					hand[l] = f
				case 2:
					r.agentEdit(f, insert(fmt.Sprintf("agent %d\n", i)))
				case 3:
					r.agentShell(fmt.Sprintf("mkdir -p dir; echo agent %d >> %s", i, f))
				case 4:
					mine := false
					for _, x := range hand {
						mine = mine || x == f
					}
					if !mine { // an agent deleting your line is its change to undo, tested elsewhere
						r.agentShell("rm -f " + f)
					}
				}
			}
			before := r.state()
			out := r.cli("rewind", "--yes")
			after := r.state()
			for l, f := range hand {
				if !strings.Contains(after[f], l) {
					t.Errorf("lost %q from %s", l, f)
				}
			}
			if strings.Contains(out, "nothing to restore") {
				same(t, after, before, "after a rewind that found nothing to do")
				return
			}
			r.cli("rewind", "--undo", "--yes")
			same(t, r.state(), before, "after undo")
		})
	}
}

func TestRewindSaysWhenItUndoesLaterTasks(t *testing.T) {
	r := repo(t)
	r.prompt("first")
	r.agentEdit("a.txt", "agent\n")
	r.testsPass()
	const note = "also undoes the agent's work on your"
	r.agentEdit("b.txt", "agent\n")
	if out := r.cli("rewind", "--dry-run"); strings.Contains(out, note) {
		t.Errorf("only one task, but:\n%s", out)
	}
	r.prompt("second")
	r.agentEdit("dir/c.txt", "agent\n")
	r.prompt("third")
	r.agentEdit("dir/c.txt", "again\n")
	if out := r.cli("rewind", "--dry-run"); !strings.Contains(out, note+" 2 message(s)") {
		t.Errorf("no word about the two later tasks:\n%s", out)
	}
	if out := r.cli("rewind", "--start", "--dry-run"); strings.Contains(out, note) {
		t.Errorf("--start undoes one task, but:\n%s", out)
	}
}
