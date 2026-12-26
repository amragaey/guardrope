package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

const (
	demoCode = "export const total = (prices) =>\n  prices.reduce((sum, p) => sum + p, 0);\n\n// Prices are in euros.\n"
	demoTest = "test(\"adds prices\", () => {\n  expect(total([2, 3])).toBe(5);\n});\n"
	demoBad  = "export const total = (prices, discount) =>\n  prices.reduce((sum, p) => sum + p * discount, 0);\n\n// Prices are in euros.\n"
	demoYour = "// Ask Sam about VAT.\n"
)

// demo plays a scripted agent session in a temporary folder. Only the agent is
// scripted: its steps go through the real hook, and the rewind is the real one.
func demo() (err error) {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("the demo needs git, which isn't installed")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	temp, err := os.MkdirTemp("", "guardrope-demo-")
	if err != nil {
		return err
	}
	clean := func() error {
		err := os.RemoveAll(temp)
		for i := 0; i < 20 && err != nil; i++ { // a background task may still be finishing
			time.Sleep(100 * time.Millisecond)
			err = os.RemoveAll(temp)
		}
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	go func() {
		<-stop
		_ = clean()
		os.Exit(130)
	}()
	defer func() { err = errors.Join(err, clean()) }()

	dir, err := filepath.EvalSymlinks(temp)
	if err != nil {
		return err
	}
	project := filepath.Join(dir, "shop")
	code, test := filepath.Join(project, "total.js"), filepath.Join(project, "total.test.js")
	if err := errors.Join(os.Mkdir(project, 0o755), os.WriteFile(code, []byte(demoCode), 0o644), os.WriteFile(test, []byte(demoTest), 0o644)); err != nil {
		return err
	}

	run := func(stdin []byte, args ...string) (string, error) {
		c := exec.Command(exe, args...)
		c.Dir, c.Stdin = project, bytes.NewReader(stdin)
		c.Env = append(os.Environ(), "GUARDROPE_HOME="+filepath.Join(dir, "home"), "CLAUDE_PROJECT_DIR="+project)
		out, err := c.CombinedOutput()
		return string(out), err
	}
	calls := 0
	// send delivers one event as Claude Code does, and returns why it was blocked, if it was.
	send := func(event, tool string, more map[string]any) (string, error) {
		m := map[string]any{"session_id": "demo", "cwd": project, "hook_event_name": event, "tool_name": tool, "tool_use_id": fmt.Sprint("demo", calls)}
		for k, v := range more {
			m[k] = v
		}
		b, err := json.Marshal(m)
		if err != nil {
			return "", err
		}
		out, err := run(b, "hook")
		var reply struct {
			Hook struct {
				Reason string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		if err == nil && out != "" {
			err = json.Unmarshal([]byte(out), &reply)
		}
		return reply.Hook.Reason, err
	}
	// step is one tool call of the scripted agent.
	step := func(tool string, input map[string]any, fail, out string, change func() error) (string, error) {
		calls++
		blocked, err := send("PreToolUse", tool, map[string]any{"tool_input": input})
		if err != nil || blocked != "" {
			return blocked, err
		}
		if change != nil {
			if err := change(); err != nil {
				return "", err
			}
		}
		if fail != "" {
			return send("PostToolUseFailure", tool, map[string]any{"tool_input": input, "error": fail})
		}
		return send("PostToolUse", tool, map[string]any{"tool_input": input, "tool_response": map[string]any{"stdout": out, "stderr": "", "interrupted": false}})
	}

	pause := func(time.Duration) {}
	if st, err := os.Stdout.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		pause = time.Sleep // someone is reading along
	}
	say := func(who, what string) {
		fmt.Printf("%-10s %s\n", who, strings.ReplaceAll(strings.TrimSpace(what), "\n", "\n"+strings.Repeat(" ", 11)))
		pause(1800 * time.Millisecond)
	}

	fmt.Print("This plays a short session in a temporary folder. The agent and its test\nresults are scripted, but Guardrope's answers are real. Your own projects are\nnot touched.\n\n")
	pause(2 * time.Second)

	if out, err := run(nil, "prepare", project); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	say("You", "\"Add a discount to total().\"")
	if _, err := send("UserPromptSubmit", "", map[string]any{"prompt": "Add a discount to total()."}); err != nil {
		return err
	}
	npm := map[string]any{"command": "npm test"}
	if _, err := step("Bash", npm, "", "Tests: 1 passed, 1 total", nil); err != nil {
		return err
	}
	say("Agent", "runs `npm test`: 1 passed")
	if _, err := step("Edit", map[string]any{"file_path": code, "old_string": demoCode, "new_string": demoBad}, "", "", func() error {
		return os.WriteFile(code, []byte(demoBad), 0o644)
	}); err != nil {
		return err
	}
	say("Agent", "edits total.js, and breaks it")
	if err := os.WriteFile(code, []byte(demoBad+demoYour), 0o644); err != nil {
		return err
	}
	say("You", "add a line to the same file by hand: "+demoYour)
	if _, err := step("Bash", npm, "Exit code 1\nadds prices: expected 5, received NaN\nTests: 1 failed, 1 total", "", nil); err != nil {
		return err
	}
	say("Agent", "runs `npm test`: 1 failed, expected 5, received NaN")
	blocked, err := step("Edit", map[string]any{"file_path": test, "old_string": "test(\"adds", "new_string": "test.skip(\"adds"}, "", "", nil)
	if err != nil {
		return err
	}
	if _, err := send("PostToolBatch", "", nil); err != nil {
		return err
	}
	say("Agent", "tries to skip the failing test instead of fixing the code")
	if blocked == "" {
		return errors.New("the demo went wrong: this step should have been blocked")
	}
	fmt.Println()
	say("BLOCKED", wrap(blocked, 68))
	pause(3 * time.Second)

	fmt.Print("\nNow you go back to when the tests passed:\n\n$ guardrope rewind --yes\n")
	pause(1500 * time.Millisecond)
	out, err := run(nil, "rewind", "--yes")
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	fmt.Println(strings.TrimSpace(out))
	pause(3 * time.Second)

	got, err := os.ReadFile(code)
	if err != nil {
		return err
	}
	if string(got) != demoCode+demoYour {
		return fmt.Errorf("the demo went wrong: total.js is now\n%s", got)
	}
	fmt.Printf("\n$ cat total.js\n%s\nThe agent's change is gone, and the line you added is still there.\n\nTo use Guardrope, run `guardrope install` in your project.\n", got)
	return nil
}

// wrap breaks a message into lines of at most width characters, where it can.
func wrap(s string, width int) string {
	var b strings.Builder
	n := 0
	for i, w := range strings.Fields(s) {
		if i > 0 {
			if n+1+len(w) > width {
				b.WriteByte('\n')
				n = 0
			} else {
				b.WriteByte(' ')
				n++
			}
		}
		b.WriteString(w)
		n += len(w)
	}
	return b.String()
}
