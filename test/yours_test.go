package test

import (
	"strings"
	"testing"
	"time"
)

// before announces a call without finishing it.
func (r *run) before(name string, input map[string]any) map[string]any {
	r.t.Helper()
	m := tool(name, input)
	r.quiet(r.send("PreToolUse", m))
	return m
}

const slow = 2200 * time.Millisecond // longer than snap.quickCall

// The developer rejects a proposed edit and writes the change themselves.
func TestEditAfterRejectingTheAgentsIsYours(t *testing.T) {
	for name, then := range map[string]func(r *run){
		"then rewinds":       func(r *run) {},
		"then sends message": func(r *run) { r.prompt("I did it myself, go on") },
	} {
		t.Run(name, func(t *testing.T) {
			r := repo(t)
			r.prompt("go")
			r.agentEdit("dir/c.txt", "agent\n")
			r.before("Edit", map[string]any{"file_path": r.path("a.txt"), "old_string": "1", "new_string": "x"})
			time.Sleep(slow)
			r.put("a.txt", "by hand\n")
			then(r)
			log := r.cli("snapshots")
			first := strings.Fields(strings.Split(strings.TrimSpace(log), "\n")[strings.Count(strings.TrimSpace(log), "\n")])[0]
			r.cli("rewind", "--to", first, "--yes")
			r.want("a.txt", "by hand\n")
			r.want("dir/c.txt", "c\n")
		})
	}
}

// The agent's edit fails because the developer has just changed that file.
func TestEditThatMadeTheAgentsFailIsYours(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	m := r.before("Edit", map[string]any{"file_path": r.path("a.txt"), "old_string": "1", "new_string": "x"})
	r.put("a.txt", "by hand\n")
	m["error"] = "File has been modified since read"
	r.send("PostToolUseFailure", m)
	r.agentEdit("b.txt", "agent\n")
	r.cli("rewind", "--start", "--yes")
	r.want("a.txt", "by hand\n")
	r.want("b.txt", "b\n")
}

// A test run names a file, and the developer edits that file while it runs.
func TestEditDuringASlowCommandThatNamesTheFileIsYours(t *testing.T) {
	for _, cmd := range []string{
		"npx jest dir/c.txt",
		"sed -i '' s/1/2/ a.txt && npx jest dir/c.txt",
		"python3 - <<'EOF'\nopen('a.txt', 'w').write('x')\nEOF\nnpx jest dir/c.txt",
		"for f in a.txt; do sed -i '' s/1/2/ $f; done; npx jest dir/c.txt",
	} {
		t.Run(cmd, func(t *testing.T) {
			r := repo(t)
			r.prompt("go")
			r.does("Bash", map[string]any{"command": cmd}, "", func() {
				time.Sleep(slow)
				r.put("dir/c.txt", "by hand\n")
			})
			r.cli("rewind", "--start", "--yes")
			r.want("dir/c.txt", "by hand\n")
		})
	}
}

// Slow commands that clearly write the file are still undone.
func TestSlowCommandsThatWriteAFileAreUndone(t *testing.T) {
	for _, cmd := range []string{"sleep 2.2; echo x > a.txt", "npx prettier --write a.txt", "sleep 2.2; rm a.txt",
		"python3 - <<'EOF'\nfrom pathlib import Path\np = Path('a.txt')\np.write_text('agent')\nEOF\nnpm test",
		"for f in b.txt a.txt; do sed -i '' s/1/2/ $f; done; npm test",
		"python3 -c \"open('a.txt', 'w').write('agent')\" && npm test",
	} {
		t.Run(cmd, func(t *testing.T) {
			r := repo(t)
			r.prompt("go")
			r.does("Bash", map[string]any{"command": cmd}, "", func() {
				time.Sleep(slow)
				r.put("a.txt", "agent\n")
			})
			r.cli("rewind", "--start", "--yes")
			r.want("a.txt", ten)
		})
	}
}

// The agent takes the developer's edit for a stray change and discards it.
func TestRewindBringsBackAnEditTheAgentThrewAway(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.agentEdit("a.txt", "agent\n")
	r.put("b.txt", "b\nby hand\n")
	r.agentShell("git checkout -- b.txt")
	r.want("b.txt", "b\n")
	if out := r.cli("rewind", "--start", "--dry-run"); !strings.Contains(out, "Bring back (your edits that the agent threw away):\n  b.txt") {
		t.Errorf("the preview doesn't offer it:\n%s", out)
	}
	r.cli("rewind", "--start", "--yes")
	r.want("a.txt", ten)
	r.want("b.txt", "b\nby hand\n")
	r.cli("rewind", "--undo", "--yes")
	r.want("a.txt", "agent\n")
	r.want("b.txt", "b\n")
}

func TestRewindIsQuietAboutEditsYouUndidYourself(t *testing.T) {
	r := repo(t)
	r.prompt("go")
	r.put("b.txt", "by hand\n")
	r.agentEdit("a.txt", "agent\n")
	r.put("b.txt", "b\n")
	r.agentEdit("dir/c.txt", "agent\n")
	if out := r.cli("rewind", "--start", "--dry-run"); strings.Contains(out, "b.txt") {
		t.Errorf("b.txt is as it was, but:\n%s", out)
	}
}
