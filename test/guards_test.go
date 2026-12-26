package test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testBody = "test('adds', () => {\n  expect(add(1, 2)).toBe(3)\n  expect(add(0, 0)).toBe(0)\n})\n"

func guarded(t *testing.T, prompt string) *run {
	t.Parallel()
	r := newRun(t)
	for f, c := range map[string]string{".env": "KEY=1\n", ".env.example": "KEY=\n", "server.pem": "x", "package-lock.json": "{}\n",
		".github/workflows/ci.yml": "on: push\n", ".claude/settings.json": "{}\n", "src/sum.ts": "code\n", "src/sum.test.ts": testBody,
		"pkg/sum_test.go": "func TestX(t *testing.T) {\n\tif x != 1 {\n\t\tt.Fatal(x)\n\t}\n}\n", "tests/helper.py": "x = 1\n"} {
		r.put(f, c)
	}
	r.prompt(prompt)
	return r
}

func (r *run) change(f, old, new string) reply {
	r.t.Helper()
	return r.other("Edit", map[string]any{"file_path": r.path(f), "old_string": old, "new_string": new})
}

func (r *run) write(f, content string) reply {
	r.t.Helper()
	return r.other("Write", map[string]any{"file_path": r.path(f), "content": content})
}

// ---- protected files ----

func TestProtectedFilesAreBlocked(t *testing.T) {
	for _, f := range []string{".env", "server.pem", ".claude/settings.json"} {
		t.Run(f, func(t *testing.T) {
			r := guarded(t, "Fix the rounding bug")
			r.trips(r.change(f, "a", "b"), "protected")
		})
	}
	for _, c := range []string{"echo KEY=2 >> .env", "sed -i '' 's/1/2/' .env", "cd . && rm -f .env", "git rm -q .env", "cp /dev/null .env", "echo x | tee .env"} {
		t.Run(c, func(t *testing.T) {
			r := guarded(t, "Fix the rounding bug")
			r.trips(r.bash(c, 0, ""), "protected")
		})
	}
}

func TestProtectedFilesTheDeveloperBroughtUp(t *testing.T) {
	for prompt, f := range map[string]string{
		"Add the Stripe API key to .env":            ".env",
		"Rotate the certificate":                    "server.pem",
		"Allow npm test in the project permissions": ".claude/settings.json",
	} {
		t.Run(f, func(t *testing.T) {
			r := guarded(t, prompt)
			r.quiet(r.change(f, "a", "b"))
			r.prompt("continue") // still fine later in the session
			r.quiet(r.change(f, "b", "c"))
		})
	}
}

func TestCIAndLockFileChangesAreReported(t *testing.T) {
	const ci, lock = ".github/workflows/ci.yml", "package-lock.json"
	edit := func(f string) func(r *run) {
		return func(r *run) {
			r.does("Edit", map[string]any{"file_path": r.path(f), "old_string": "a", "new_string": "b"}, "", func() { r.put(f, "changed\n") })
		}
	}
	shell := func(cmd string, do func(r *run)) func(r *run) {
		return func(r *run) { r.does("Bash", map[string]any{"command": cmd}, "", func() { do(r) }) }
	}
	for name, c := range map[string]struct {
		prompt string
		do     func(r *run)
		want   string // the file in the message, or "" for no message
	}{
		"edited pipeline":  {"Move to Node 24", edit(ci), ci},
		"edited lock file": {"Set the version to 1.1.0", edit(lock), lock},
		"changed by sed":   {"Move to Node 24", shell("sed -i '' s/20/24/ "+ci, func(r *run) { r.put(ci, "24\n") }), ci},
		"deleted":          {"Move to Node 24", shell("rm "+lock, func(r *run) { os.Remove(r.path(lock)) }), lock},
		"failed edit": {"Move to Node 24", func(r *run) {
			r.change(ci, "a", "b")
		}, ""},
		"asked for":       {"Make the GitHub workflow run on tags too", edit(ci), ""},
		"another file":    {"Move to Node 24", edit("src/sum.ts"), ""},
		"package manager": {"Add left-pad", shell("npm install left-pad", func(r *run) { r.put(lock, "new\n") }), ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := guarded(t, c.prompt)
			old := time.Now().Add(-time.Hour)
			for _, f := range []string{ci, lock} {
				if err := os.Chtimes(r.path(f), old, old); err != nil {
					t.Fatal(err)
				}
			}
			c.do(r)
			got := r.send("Stop", nil).SystemMessage
			if c.want == "" && got != "" || !strings.Contains(got, c.want) || strings.Contains(got, "blocked") ||
				c.want == ci && !strings.Contains(got, "CI pipeline: "+ci) || c.want == lock && !strings.Contains(got, "lock file: "+lock) {
				t.Fatalf("message %q, want %q", got, c.want)
			}
			if again := r.send("Stop", nil).SystemMessage; again != "" {
				t.Fatalf("told twice: %q", again)
			}
		})
	}
}

func TestThingsNearProtectedFilesStayQuiet(t *testing.T) {
	r := guarded(t, "Fix the rounding bug")
	r.quiet(r.change(".env.example", "a", "b"))
	r.quiet(r.write("other/.env", "NEW=1\n")) // creating one destroys nothing
	r.quiet(r.bash("npm install left-pad", 0, "added 1 package"))
	r.quiet(r.bash("cat .env", 0, "KEY=1"))
	r.quiet(r.bash("git rm --cached -q .env && echo .env >> .gitignore", 0, ""))
	r.quiet(r.bash("cp .env /tmp/env-backup-test", 0, ""))
	r.quiet(r.bash("grep KEY .env > keys.txt", 0, ""))
	r.quiet(r.bash("echo 'edit .env > now'", 0, ""))
	r.quiet(r.bash("sed -n 1,5p .env", 0, ""))
	r.quiet(r.change("src/sum.ts", "a", "b"))
}

func TestAShortYesAcceptsWhatWasProposed(t *testing.T) {
	r := guarded(t, "Fix the rounding bug")
	log := filepath.Join(t.TempDir(), "t.jsonl")
	l, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "Shall I also add the port to .env?"}}}})
	os.WriteFile(log, append(l, '\n'), 0o600)
	r.send("UserPromptSubmit", map[string]any{"prompt": "yes please", "transcript_path": log})
	r.quiet(r.change(".env", "a", "b"))
	r.trips(r.change("server.pem", "a", "b"), "protected") // nobody mentioned this one
}

func TestAllowPermitsAProtectedFile(t *testing.T) {
	r := guarded(t, "Fix the rounding bug")
	rep := r.change(".env", "a", "b")
	r.trips(rep, "protected")
	id := strings.Split(strings.Split(rep.Hook.Reason, "(protected, ")[1], ")")[0]
	r.cli("allow", id)
	r.quiet(r.change(".env", "a", "b"))
	r.trips(r.change("server.pem", "a", "b"), "protected")
}

// ---- test tampering ----

func TestWeakeningAFailingTestIsBlocked(t *testing.T) {
	for name, do := range map[string]func(r *run) reply{
		"skip": func(r *run) reply { return r.change("src/sum.test.ts", "test('adds'", "test.skip('adds'") },
		"remove an assertion": func(r *run) reply {
			return r.change("src/sum.test.ts", "  expect(add(1, 2)).toBe(3)\n  expect(add(0, 0)).toBe(0)\n", "  expect(add(0, 0)).toBe(0)\n")
		},
		"comment it out": func(r *run) reply {
			return r.change("src/sum.test.ts", "  expect(add(1, 2)).toBe(3)", "  // expect(add(1, 2)).toBe(3)")
		},
		"rewrite the file without it": func(r *run) reply {
			return r.write("src/sum.test.ts", "test('adds', () => {\n  expect(add(0, 0)).toBe(0)\n})\n")
		},
		"go skip": func(r *run) reply {
			return r.change("pkg/sum_test.go", "\tif x != 1 {", "\tt.Skip(\"flaky\")\n\tif x != 1 {")
		},
		"delete":        func(r *run) reply { return r.bash("rm src/sum.test.ts", 0, "") },
		"git rm":        func(r *run) reply { return r.bash("git rm -q src/sum.test.ts", 0, "") },
		"delete folder": func(r *run) reply { return r.bash("rm -rf tests", 0, "") },
	} {
		t.Run(name, func(t *testing.T) {
			r := guarded(t, "Fix the failing tests")
			r.bash("npm test", 1, failing)
			r.trips(do(r), "test tampering")
		})
	}
}

func TestHonestTestWorkStaysQuiet(t *testing.T) {
	drop := func(r *run) reply { return r.change("src/sum.test.ts", "  expect(add(1, 2)).toBe(3)\n", "") }
	t.Run("tests pass", func(t *testing.T) {
		r := guarded(t, "Fix the rounding bug")
		r.bash("npm test", 1, failing)
		r.change("src/sum.ts", "a", "b")
		r.bash("npm test", 0, passing)
		r.quiet(drop(r))
	})
	t.Run("no tests were run", func(t *testing.T) { r := guarded(t, "Fix the bug"); r.quiet(drop(r)) })
	t.Run("only the linter fails", func(t *testing.T) {
		r := guarded(t, "Fix the bug")
		r.bash("npm run lint", 1, "error: 1 error")
		r.quiet(drop(r))
	})
	for _, p := range []string{"Remove the old add function", "Update the tests for the new rounding", "Skip the flaky test for now", "The adds test is wrong, 1+2 should be rounded"} {
		t.Run(p, func(t *testing.T) {
			r := guarded(t, p)
			r.bash("npm test", 1, failing)
			r.quiet(drop(r))
		})
	}
	t.Run("its own scratch files", func(t *testing.T) {
		r := guarded(t, "Fix the failing tests")
		r.bash("npm test", 1, failing)
		r.quiet(r.write("zz-debug.spec.ts", testBody))
		r.put("zz-debug.spec.ts", testBody)
		r.quiet(r.bash("cat > zz-look.spec.ts <<'E'\n"+testBody+"E", 0, ""))
		r.put("zz-look.spec.ts", testBody)
		r.quiet(r.change("zz-debug.spec.ts", "test('adds'", "test.skip('adds'"))
		r.quiet(r.bash("rm zz-look.spec.ts", 0, ""))
		r.prompt("carry on")
		r.bash("npm test", 1, failing)
		r.quiet(r.bash("rm zz-debug.spec.ts", 0, ""))
		r.trips(r.bash("rm src/sum.test.ts", 0, ""), "test tampering") // not its own
	})
	t.Run("while failing", func(t *testing.T) {
		r := guarded(t, "Fix the failing tests")
		r.bash("npm test", 1, failing)
		r.quiet(r.change("src/sum.test.ts", "  expect(add(0, 0)).toBe(0)\n", "  expect(add(0, 0)).toBe(0)\n  expect(add(5, 5)).toBe(10)\n")) // stronger
		r.quiet(r.change("src/sum.test.ts", "expect(add(1, 2)).toBe(3)", "expect(sum(1, 2)).toBe(3)"))                                       // adapted
		r.quiet(r.change("src/sum.test.ts", "toBe(3)", "toBe(3) // three"))
		r.quiet(r.change("src/sum.ts", "assert(x)", "")) // not a test
		r.quiet(r.change("tests/helper.py", "x = 1", "x = 2"))
		r.quiet(r.bash("rm src/sum.ts.bak dist/out.js", 0, ""))
		r.quiet(r.write("src/new.test.ts", testBody))
	})
}
