// Package test sends real hook JSON to the real program.
package test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "guardrope-test")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "guardrope")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/guardrope").CombinedOutput(); err != nil {
		fmt.Println(string(out))
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type run struct {
	t             *testing.T
	home, project string
	agent         string
	env           []string
}

func newRun(t *testing.T) *run {
	r := &run{t: t, home: t.TempDir(), project: t.TempDir()}
	os.WriteFile(filepath.Join(r.home, "tidied"), nil, 0o600) // cleanup has its own tests
	t.Cleanup(r.explain)
	t.Cleanup(r.settle) // runs before the folders are deleted
	return r
}

// explain shows what a failed test can't: errors and snapshots that were skipped.
func (r *run) explain() {
	if !r.t.Failed() {
		return
	}
	logs, _ := filepath.Glob(filepath.Join(r.home, "errors", "*"))
	more, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*", "log.jsonl"))
	for _, l := range append(logs, more...) {
		b, _ := os.ReadFile(l)
		for _, line := range strings.Split(string(b), "\n") {
			if line != "" && (!strings.HasSuffix(l, ".jsonl") || strings.Contains(line, `"k":"gap"`)) {
				r.t.Log(filepath.Base(l), line)
			}
		}
	}
}

// settle waits for a first snapshot being taken in the background.
func (r *run) settle() {
	defer func() { // one may have started that finds nothing left to do
		for i := 0; i < 500 && exec.Command("pgrep", "-f", "prepare "+r.project).Run() == nil; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		dirs, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*"))
		ready, _ := filepath.Glob(filepath.Join(r.home, "snapshots", "*", "ready"))
		if len(dirs) == len(ready) {
			if len(dirs) > 0 {
				for _, d := range dirs { // whoever is still writing holds the lock
					if f, err := os.OpenFile(filepath.Join(d, "lock"), os.O_RDWR, 0); err == nil {
						syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
						f.Close()
					}
				}
			}
			return
		}
	}
	r.t.Error("the first snapshot never finished")
}

func start(t *testing.T) *run {
	t.Parallel()
	r := newRun(t)
	r.prompt("Fix the failing test")
	return r
}

type reply struct {
	Continue      *bool  `json:"continue"`
	StopReason    string `json:"stopReason"`
	SystemMessage string `json:"systemMessage"`
	Hook          struct {
		Decision string `json:"permissionDecision"`
		Reason   string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func (r *run) raw(stdin string) string {
	r.t.Helper()
	c := exec.Command(bin, "hook")
	c.Env = append(append(os.Environ(), "GUARDROPE_HOME="+r.home, "CLAUDE_PROJECT_DIR="+r.project), r.env...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.Output()
	if err != nil {
		r.t.Fatalf("a hook must always exit 0: %v", err)
	}
	return string(out)
}

func (r *run) send(event string, more map[string]any) reply {
	r.t.Helper()
	m := map[string]any{"session_id": "s1", "transcript_path": "/x.jsonl", "cwd": r.project, "prompt_id": "p",
		"permission_mode": "auto", "hook_event_name": event}
	if r.agent != "" {
		m["agent_id"], m["agent_type"] = r.agent, "general-purpose"
	}
	for k, v := range more {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	var rep reply
	if out := r.raw(string(b)); out != "" {
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			r.t.Fatalf("bad reply %q: %v", out, err)
		}
	}
	return rep
}

func (r *run) prompt(p string) { r.t.Helper(); r.send("UserPromptSubmit", map[string]any{"prompt": p}) }

func tool(name string, input map[string]any) map[string]any {
	return map[string]any{"tool_name": name, "tool_input": input, "tool_use_id": "toolu_01"}
}

// bash runs a command through before and after hooks. A nonzero exit is
// delivered as PostToolUseFailure, as Claude Code does.
func (r *run) bash(cmd string, exit int, out string) reply {
	r.t.Helper()
	m := tool("Bash", map[string]any{"command": cmd, "description": "d"})
	rep := r.send("PreToolUse", m)
	if rep.Hook.Decision == "deny" {
		return rep
	}
	if exit != 0 {
		m["error"], m["is_interrupt"], m["duration_ms"] = fmt.Sprintf("Exit code %d\n%s", exit, out), false, 12
		r.send("PostToolUseFailure", m)
	} else {
		m["tool_response"] = map[string]any{"stdout": out, "stderr": "", "interrupted": false, "isImage": false, "noOutputExpected": false}
		r.send("PostToolUse", m)
	}
	return rep
}

func (r *run) other(name string, input map[string]any) reply {
	r.t.Helper()
	m := tool(name, input)
	rep := r.send("PreToolUse", m)
	if rep.Hook.Decision != "deny" {
		m["tool_response"] = map[string]any{"ok": true}
		r.send("PostToolUse", m)
	}
	return rep
}

func (r *run) edit(file string) reply {
	r.t.Helper()
	return r.other("Edit", map[string]any{"file_path": filepath.Join(r.project, file), "old_string": "a", "new_string": "b"})
}

func (r *run) read(file string) { r.t.Helper(); r.other("Read", map[string]any{"file_path": file}) }

func (r *run) cli(args ...string) string {
	r.t.Helper()
	out, err := r.try(args...)
	if err != nil {
		r.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func (r *run) try(args ...string) (string, error) {
	c := exec.Command(bin, args...)
	c.Dir = r.project
	c.Env = append(os.Environ(), "GUARDROPE_HOME="+r.home)
	out, err := c.CombinedOutput()
	return string(out), err
}

func (r *run) quiet(rep reply) {
	r.t.Helper()
	if rep.Hook.Decision != "" {
		r.t.Fatalf("should not trip, but: %s", rep.Hook.Reason)
	}
}

func (r *run) trips(rep reply, kind string) {
	r.t.Helper()
	if rep.Hook.Decision != "deny" || !strings.Contains(rep.Hook.Reason, "("+kind+",") {
		r.t.Fatalf("should trip %q, got %+v", kind, rep)
	}
}

const failing = "FAIL src/sum.test.ts\n  ● adds\n    expect(received).toBe(expected)\n    Expected: 3\n    Received: 4\n      at src/sum.test.ts:12:5\nTests: 1 failed, 4 passed\nTime: 1.23 s"

// ---- blind retry ----

func TestBlindRetryBlocksFourthAttempt(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, failing))
	}
	rep := r.bash("npm test", 1, failing)
	r.trips(rep, "blind retry")
	if !strings.Contains(rep.Hook.Reason, "failed 3 times") || rep.Continue != nil {
		t.Fatalf("unexpected reply: %+v", rep)
	}
}

func TestBlindRetryIgnoresNoise(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, fmt.Sprintf("2026-12-23T10:00:0%d.123Z Error: bad pointer 0x7ff%d at src/a.ts:%d:7\nTime: %d.31 s", i, i, 10+i, i)))
	}
	r.trips(r.bash("npm test", 1, "x"), "blind retry")
}

func TestBlindRetrySeesFailuresHiddenByAPipe(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test 2>&1 | tail -20", 0, failing))
	}
	r.trips(r.bash("npm test 2>&1 | tail -20", 0, failing), "blind retry")
}

func TestBlindRetryIgnoresTodoUpdates(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, failing))
		r.other("TodoWrite", map[string]any{"todos": []any{}})
	}
	r.trips(r.bash("npm test", 1, failing), "blind retry")
}

func TestRetryHealthy(t *testing.T) {
	cases := map[string]func(r *run){
		"error changes": func(r *run) {
			for n := 9; n > 0; n-- {
				r.quiet(r.bash("npm test", 1, fmt.Sprintf("%d failed", n)))
			}
		},
		"expected value changes": func(r *run) {
			for n := 0; n < 6; n++ {
				r.quiet(r.bash("npm test", 1, fmt.Sprintf("Expected: 3\nReceived: %d", n)))
			}
		},
		"timeout value changes": func(r *run) {
			for n := 1; n < 7; n++ {
				r.quiet(r.bash("npm test", 1, fmt.Sprintf("AssertionError: expected 9 seconds, received %d seconds", n)))
			}
		},
		"investigates first": func(r *run) {
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("npm test", 1, failing))
				r.read("/src/sum.ts")
			}
		},
		"investigates through the shell": func(r *run) {
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("npm test", 1, failing))
				r.quiet(r.bash("cat src/sum.ts", 0, "code"))
			}
		},
		"different commands": func(r *run) {
			for i := 0; i < 8; i++ {
				r.quiet(r.bash(fmt.Sprintf("ls /missing%d", i), 1, "No such file"))
			}
		},
		"no output to compare": func(r *run) {
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("grep -q TODO src/a.ts", 1, ""))
			}
		},
		"passing check repeated": func(r *run) {
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("npm test", 0, "Tests: 5 passed, 0 failed"))
			}
		},
		"reading a log about failures": func(r *run) {
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("cat jest.log", 0, failing))
			}
		},
		"interrupted": func(r *run) {
			m := tool("Bash", map[string]any{"command": "npm test"})
			m["error"], m["is_interrupt"] = "Exit code 1\n"+failing, true
			for i := 0; i < 5; i++ {
				r.quiet(r.send("PreToolUse", m))
				r.send("PostToolUseFailure", m)
			}
		},
		"developer sends a message": func(r *run) {
			for i := 0; i < 3; i++ {
				r.quiet(r.bash("npm test", 1, failing))
			}
			r.prompt("I fixed the config, try again")
			r.quiet(r.bash("npm test", 1, failing))
		},
		"another agent edited meanwhile": func(r *run) {
			for i := 0; i < 3; i++ {
				r.quiet(r.bash("npm test", 1, failing))
			}
			r.agent = "sub1"
			r.edit("a.ts")
			r.agent = ""
			r.quiet(r.bash("npm test", 1, failing))
		},
		"failures split across subagents": func(r *run) {
			for i := 0; i < 6; i++ {
				r.agent = fmt.Sprint("sub", i)
				r.quiet(r.bash("npm test", 1, failing))
			}
		},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) { f(start(t)) })
	}
}

func TestSubagentNoticeDoesNotReset(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, failing))
	}
	r.prompt("<task-notification>\n<task-id>a1</task-id>")
	r.trips(r.bash("npm test", 1, failing), "blind retry")
}

// ---- stuck ----

func (r *run) rounds(n int, change func(), out string) {
	r.t.Helper()
	for i := 0; i < n; i++ {
		change()
		r.quiet(r.bash("npm test", 1, out))
	}
}

func TestStuckAfterFourRounds(t *testing.T) {
	r := start(t)
	r.bash("npm test", 1, failing)
	r.rounds(4, func() { r.quiet(r.edit("sum.ts")) }, failing)
	r.trips(r.edit("sum.ts"), "stuck")
	r.quiet(r.edit("sum.ts")) // one call is blocked, then work goes on
}

func TestStuckThroughShellEditsAndPipes(t *testing.T) {
	r := start(t)
	r.bash("npm test | tail -5", 0, failing)
	for i := 0; i < 4; i++ {
		r.quiet(r.bash("sed -i '' s/a/b/ sum.ts", 0, ""))
		r.quiet(r.bash("npm test 2>&1 | tail -20", 0, failing))
	}
	r.trips(r.bash("cat > sum.ts <<'EOF'\nx\nEOF", 0, ""), "stuck")
}

func TestStuckHealthy(t *testing.T) {
	cases := map[string]func(r *run){
		"three rounds only": func(r *run) {
			r.bash("npm test", 1, failing)
			r.rounds(3, func() { r.edit("a.ts") }, failing)
			r.quiet(r.edit("a.ts"))
		},
		"steady progress": func(r *run) {
			for n := 12; n > 0; n-- {
				r.quiet(r.edit("a.ts"))
				r.quiet(r.bash("npm test", 1, fmt.Sprintf("%d failed", n)))
			}
		},
		"many edits before one check": func(r *run) {
			r.bash("npm test", 1, failing)
			for i := 0; i < 20; i++ {
				r.quiet(r.edit("a.ts"))
			}
		},
		"fixed in the middle": func(r *run) {
			r.bash("npm test", 1, failing)
			r.rounds(3, func() { r.edit("a.ts") }, failing)
			r.edit("a.ts")
			r.bash("npm test", 0, "5 passed")
			r.edit("a.ts")
			r.bash("npm test", 1, failing)
			r.rounds(3, func() { r.quiet(r.edit("a.ts")) }, failing)
			r.quiet(r.edit("a.ts"))
		},
		"reading and checking are never blocked": func(r *run) {
			r.bash("npm test", 1, failing)
			r.rounds(4, func() { r.quiet(r.edit("a.ts")) }, failing)
			r.quiet(r.other("Read", map[string]any{"file_path": "/a"}))
			r.quiet(r.bash("npm test", 1, failing))
		},
		"a subagent is not blamed for other agents' edits": func(r *run) {
			for i := 0; i < 6; i++ {
				r.agent = ""
				r.quiet(r.edit("a.ts"))
				r.agent = "sub1"
				r.quiet(r.bash("npm test", 1, failing))
				r.read("/a")
			}
			r.quiet(r.edit("b.ts"))
		},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) { f(start(t)) })
	}
}

// ---- escalation, allow, log ----

func TestEscalationEndsTurnOnThirdTrip(t *testing.T) {
	r := start(t)
	for i := 0; i < 3; i++ {
		r.bash("npm test", 1, failing)
	}
	one, two, three := r.bash("npm test", 1, failing), r.bash("npm test", 1, failing), r.bash("npm test", 1, failing)
	r.trips(one, "blind retry")
	r.trips(two, "blind retry")
	r.trips(three, "blind retry")
	if one.Continue != nil || two.Continue != nil || !strings.Contains(two.Hook.Reason, "Set this part aside") {
		t.Fatal("the first two trips must let the run continue")
	}
	if three.Continue == nil || *three.Continue || three.StopReason == "" {
		t.Fatalf("the third trip must end the turn: %+v", three)
	}
}

func TestStuckEscalates(t *testing.T) {
	r := start(t)
	r.bash("npm test", 1, failing)
	for want := 1; want <= 3; want++ {
		r.rounds(4, func() { r.quiet(r.edit("sum.ts")) }, failing)
		rep := r.edit("sum.ts")
		r.trips(rep, "stuck")
		if ended := rep.Continue != nil; ended != (want == 3) {
			t.Fatalf("trip %d: ended=%v", want, ended)
		}
	}
}

func TestWaitingBeforeEachTryIsNotABlindRetry(t *testing.T) {
	const pending = "Error: checks still pending"
	for cmd, healthy := range map[string]bool{
		"sleep 30 && gh pr checks 12":           true,
		"cd app && sleep 5; curl -f localhost":  true,
		"while true; do sleep 5; ./ready; done": true,
		"gh pr checks 12":                       false,
		"echo sleep 30 && gh pr checks 12":      false,
		"./sleep-test && gh pr checks 12":       false,
	} {
		t.Run(cmd, func(t *testing.T) {
			r := start(t)
			for i := 0; i < 3; i++ {
				r.quiet(r.bash(cmd, 1, pending))
			}
			if last := r.bash(cmd, 1, pending); healthy {
				r.quiet(last)
			} else {
				r.trips(last, "blind retry")
			}
		})
	}
}

func TestSummaryReportAndAllow(t *testing.T) {
	r := start(t)
	for i := 0; i < 4; i++ {
		r.bash("npm test", 1, failing)
	}
	sum := r.send("Stop", nil)
	if !strings.Contains(sum.SystemMessage, "blocked 1 step") {
		t.Fatalf("summary: %+v", sum)
	}
	if again := r.send("Stop", nil); again.SystemMessage != "" {
		t.Fatal("the summary must appear once")
	}
	rep := r.cli("report")
	if !strings.Contains(rep, "blind retry") {
		t.Fatalf("report: %s", rep)
	}
	id := strings.Fields(rep)[2]
	r.cli("allow", id)
	r.quiet(r.bash("npm test", 1, failing))
	if !strings.Contains(r.cli("report"), "[allowed]") {
		t.Fatal("the report must show the decision")
	}
}

func TestQuietRunSaysNothing(t *testing.T) {
	r := start(t)
	r.edit("a.ts")
	r.bash("npm test", 0, "5 passed")
	if s := r.send("Stop", nil); s.SystemMessage != "" {
		t.Fatal("no trips, no message")
	}
}

func TestAgentCannotOverrideGuardrope(t *testing.T) {
	r := start(t)
	for _, c := range []string{"guardrope allow abc123", "cd /x && /usr/local/bin/guardrope uninstall", "GUARDROPE_HOME=/x guardrope rewind"} {
		if rep := r.bash(c, 0, ""); rep.Hook.Decision != "deny" {
			t.Errorf("%q must be blocked", c)
		}
	}
	r2 := newRun(t)
	r2.quiet(r2.bash("guardrope report", 0, ""))
	r2.quiet(r2.bash("grep 'guardrope allow' README.md", 0, ""))
}

// ---- failure and concurrency ----

func TestCrashLetsTheAgentContinueThenSwitchesOff(t *testing.T) {
	r := start(t)
	r.env = []string{"GUARDROPE_TEST_CRASH=1"}
	for i := 0; i < 3; i++ {
		r.quiet(r.bash("npm test", 1, failing))
	}
	r.env = nil
	if s := r.send("Stop", nil); !strings.Contains(s.SystemMessage, "off for this session") {
		t.Fatalf("the developer must be told: %+v", s)
	}
	if s := r.send("Stop", nil); s.SystemMessage != "" {
		t.Fatal("only once")
	}
}

func TestBadInputIsIgnored(t *testing.T) {
	r := start(t)
	for _, s := range []string{"", "{", "null", "[]", `{"hook_event_name":"FutureEvent"}`, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":"odd"}`} {
		if out := r.raw(s); out != "" {
			t.Errorf("%q gave %q", s, out)
		}
	}
}

func TestParallelHooksLoseNothing(t *testing.T) {
	r := start(t)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := tool("Bash", map[string]any{"command": fmt.Sprint("ls ", i)})
			m["error"] = "Exit code 1\nNo such file"
			r.send("PostToolUseFailure", m)
		}()
	}
	wg.Wait()
	b, err := os.ReadFile(filepath.Join(r.home, "sessions", "s1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !json.Valid([]byte(l)) {
			t.Fatalf("torn line %q", l)
		}
		n++
	}
	if n != 41 {
		t.Fatalf("got %d lines, want 41", n)
	}
}

// "| tail" can cut off the summary, leaving only the details of the failure.
func TestFailureWithoutItsSummary(t *testing.T) {
	const nodeTail = "test at src/sum.test.js:5:1\n✖ adds (0.422833ms)\n  AssertionError [ERR_ASSERTION]: -1 == 3\n      at TestContext.<anonymous> (file:///x/src/sum.test.js:6:10) {\n    actual: -1,\n    expected: 3,\n  }"
	const chaiTail = "  1) adds:\n\n      AssertionError: expected -1 to equal 3\n      at Context.<anonymous> (test/sum.js:6:10)"
	for _, out := range []string{nodeTail, chaiTail} {
		t.Run("", func(t *testing.T) {
			r := start(t)
			for i := 0; i < 3; i++ {
				r.quiet(r.bash("npm test 2>&1 | tail -15", 0, out))
			}
			r.trips(r.bash("npm test 2>&1 | tail -15", 0, out), "blind retry")
		})
	}
	t.Run("passing", func(t *testing.T) {
		r := start(t)
		for i := 0; i < 5; i++ {
			r.quiet(r.bash("npm test 2>&1 | tail -15", 0, "✔ throws an AssertionError on bad input (0.4ms)\nℹ pass 5\nℹ fail 0"))
			r.quiet(r.bash("npm run lint | tail -5", 0, "✖ 3 problems (0 errors, 3 warnings)"))
		}
	})
}

func TestRepeatingOnRequestStaysQuiet(t *testing.T) {
	for _, p := range []string{"npm test is flaky, see how often it fails", "Run npm test 6 times", "Repeat npm test a few times", "Retry npm test until it succeeds"} {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			r := newRun(t)
			r.prompt(p)
			for i := 0; i < 6; i++ {
				r.quiet(r.bash("npm test", 1, failing))
			}
			r.prompt("Now fix the sum function") // the next task did not ask for it
			for i := 0; i < 3; i++ {
				r.quiet(r.bash("npm test", 1, failing))
			}
			r.trips(r.bash("npm test", 1, failing), "blind retry")
		})
	}
	for _, p := range []string{"Keep going until all tests pass", "Fix the bug that shows up three lines down", "It fails every time, fix it"} {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			r := newRun(t)
			r.prompt(p)
			for i := 0; i < 3; i++ {
				r.quiet(r.bash("npm test", 1, failing))
			}
			r.trips(r.bash("npm test", 1, failing), "blind retry")
		})
	}
}
