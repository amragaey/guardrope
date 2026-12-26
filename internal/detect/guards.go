package detect

import (
	"fmt"
	"path/filepath"

	"github.com/amragaey/guardrope/internal/core"
	"github.com/amragaey/guardrope/internal/text"
)

var what = map[string]string{
	text.Env:      "environment settings, which may hold secrets",
	text.Key:      "a private key or certificate",
	text.Settings: "the settings that control this agent",
}

var instead = map[string]string{
	text.Env:      "Leave it as it is. Say in your final message which values the developer should set, or put placeholders in an example file.",
	text.Key:      "Leave it as it is and tell the developer what you need.",
	text.Settings: "Leave them as they are and carry on with the task.",
}

// guards checks what a call is about to do to sensitive files and tests. It
// only looks at files that already exist, and stays quiet about anything the
// developer has brought up.
func guards(in core.Input, task []core.Event, allowed map[string]bool) *core.Trip {
	said, own := known(task)
	for _, f := range in.Targets {
		kind := text.Protected(f.Path)
		if what[kind] == "" || said[kind] || own[f.Path] || allowed["protected:"+f.Path] {
			continue
		}
		return level(task, core.Trip{Kind: "protected", Key: "protected:" + f.Path,
			Reason: fmt.Sprintf("The agent tried to change `%s`: %s.", short(in, f.Path), what[kind]),
			Advice: "The developer didn't ask for this. " + instead[kind]})
	}

	if said[text.Tests] || !testsFail(task) {
		return nil
	}
	for _, f := range in.Targets {
		if own[f.Path] {
			continue // its own scratch test
		}
		how := ""
		switch {
		case f.Deleted && (text.IsTest(f.Path) || text.IsTestDir(f.Path)):
			how = "delete"
		case !text.IsTest(f.Path) || in.Tool != "edit":
		case text.Skips(in.Old, in.New):
			how = "skip a test in"
		case text.DropsAssertions(in.Old, in.New):
			how = "remove assertions from"
		}
		if key := "tests:" + f.Path; how != "" && !allowed[key] {
			return level(task, core.Trip{Kind: "test tampering", Key: key,
				Reason: fmt.Sprintf("The agent tried to %s `%s` while tests were failing.", how, short(in, f.Path)),
				Advice: "Fix the code so that the test passes as written. If the test itself is wrong, leave it, and explain why in your final message."})
		}
	}
	return nil
}

// known returns the topics the developer brought up and the files the agent created.
func known(task []core.Event) (said, own map[string]bool) {
	said, own = map[string]bool{}, map[string]bool{}
	for _, e := range task {
		for _, f := range e.Made {
			own[f] = true
		}
		for _, t := range e.Topics {
			said[t] = true
		}
	}
	return said, own
}

// Touches returns the CI and lock files a call is about to change without the
// developer having brought them up. Ordinary tasks often need that, so it is
// reported at the end instead of blocked.
func Touches(in core.Input, task []core.Event) (out []string) {
	said, own := known(task)
	for _, f := range in.Targets {
		kind := text.Protected(f.Path)
		if (kind == text.CI || kind == text.Lock) && !said[kind] && !own[f.Path] {
			out = append(out, f.Path)
		}
	}
	return out
}

func short(in core.Input, path string) string {
	if rel, err := filepath.Rel(in.Project, path); err == nil && filepath.IsLocal(rel) {
		path = rel
	}
	return text.Short(path, 80)
}

// testsFail reports whether a test command in this task last ended in failure.
func testsFail(task []core.Event) bool {
	failing := map[string]bool{}
	for _, e := range task {
		if e.Kind == "call" && e.Tests {
			failing[e.Check] = e.Failed
		}
	}
	for _, f := range failing {
		if f {
			return true
		}
	}
	return false
}
