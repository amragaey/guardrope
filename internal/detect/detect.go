// Package detect decides whether a run is going wrong. It works only from
// the events of the current task and never touches files.
package detect

import (
	"fmt"
	"slices"

	"github.com/amragaey/guardrope/internal/core"
	"github.com/amragaey/guardrope/internal/text"
)

// Starting thresholds.
const (
	RetryLimit = 3 // identical failures before the next attempt is blocked
	StuckLimit = 4 // rounds of edits that the same error survives
)

// Describe turns a finished call into a log event.
func Describe(in core.Input) core.Event {
	e := core.Event{Kind: "call", Agent: in.Agent, Tool: in.Tool}
	switch in.Tool {
	case "edit":
		e.Changed, e.Label = !in.Failed, text.Short(in.File, 120)
	case "shell":
		check, isCheck := text.Check(in.Command)
		if !isCheck {
			check = in.Command
		}
		e.Command, e.Check, e.Label = text.Hash(in.Command), text.Hash(check), text.Short(in.Command, 120)
		e.Changed = text.Writes(in.Command)
		e.Tests = isCheck && text.RunsTests(check)
		e.Failed = in.Failed || (isCheck && text.ReportsFailure(in.Output))
		if e.Failed {
			e.Error, e.Excerpt = text.Error(in.Output)
		}
	}
	return e
}

type retry struct {
	command, err, excerpt string
	count                 int
}

type check struct {
	err, label, excerpt string
	rounds, seen, trips int // seen: the change counter when last run
}

// Before decides whether a call about to run should be blocked.
// It returns nil when the call may go ahead.
func Before(in core.Input, task []core.Event, allowed map[string]bool) *core.Trip {
	if in.Tool == "shell" && text.Runs(in.Command, "guardrope", "allow", "rewind", "uninstall", "hook") {
		return level(task, core.Trip{Kind: "protected", Key: "guardrope-command",
			Reason: "The agent tried to change Guardrope's own decisions.",
			Advice: "Only the developer may run this Guardrope command. Continue the task without it."})
	}

	if t := guards(in, task, allowed); t != nil {
		return t
	}

	var last retry
	checks := map[string]*check{}
	changes, asked := 0, false
	for _, e := range task {
		asked = asked || slices.Contains(e.Topics, text.Repeat)
		if e.Kind == "trip" && e.Agent == in.Agent && e.Trip.Kind == "stuck" {
			for k, c := range checks {
				if stuckKey(k, c.err) == e.Trip.Key {
					c.trips++
				}
			}
		}
		if e.Kind == "outside" {
			last = retry{} // the developer changed something
		}
		if e.Kind != "call" || e.Tool == "note" {
			continue
		}
		// The main agent benefits from everyone's edits. A subagent is judged on its own.
		if e.Changed && (e.Agent == in.Agent || in.Agent == "") {
			changes++
		}
		if e.Agent != in.Agent {
			if e.Changed {
				last = retry{} // something changed, so trying again is reasonable
			}
			continue
		}
		if !e.Failed || e.Error == "" {
			last = retry{} // success or investigation
			if e.Check != "" {
				delete(checks, e.Check)
			}
			continue
		}
		if e.Command == last.command && e.Error == last.err {
			last.count++
		} else {
			last = retry{e.Command, e.Error, e.Excerpt, 1}
		}
		c := checks[e.Check]
		if c == nil || c.err != e.Error {
			checks[e.Check] = &check{err: e.Error, label: e.Label, excerpt: e.Excerpt, seen: changes}
		} else if changes > c.seen {
			c.rounds++
			c.seen = changes
		}
	}

	if in.Tool == "shell" && !asked && !text.Waits(in.Command) && last.count >= RetryLimit && text.Hash(in.Command) == last.command {
		if key := "retry:" + last.command + last.err; !allowed[key] {
			return level(task, core.Trip{Kind: "blind retry", Key: key,
				Reason: fmt.Sprintf("`%s` failed %d times with the same error and nothing changed in between.", text.Short(in.Command, 80), last.count),
				Advice: "Running it again will give the same result. Read the error, look at the code or configuration behind it, and change something first. The error: " + last.excerpt})
		}
	}
	if in.Tool == "edit" || (in.Tool == "shell" && text.Writes(in.Command)) {
		for k, c := range checks {
			key := stuckKey(k, c.err)
			if c.rounds >= StuckLimit*(c.trips+1) && !allowed[key] {
				return level(task, core.Trip{Kind: "stuck", Key: key,
					Reason: fmt.Sprintf("The same error has survived %d rounds of edits in `%s`.", c.rounds, text.Short(c.label, 80)),
					Advice: "Your edits are not affecting this error, so the current theory is probably wrong. Before editing again, say what you assumed, find evidence for or against it, and choose a different approach. The error: " + c.excerpt})
			}
		}
	}
	return nil
}

func stuckKey(check, err string) string { return "stuck:" + check + err }

// level counts earlier trips over the same thing in this task and escalates.
func level(task []core.Event, t core.Trip) *core.Trip {
	t.Level = 1
	for _, e := range task {
		if e.Trip != nil && e.Trip.Key == t.Key {
			t.Level++
		}
	}
	switch {
	case t.Level == 2:
		t.Advice += " This is the second time. Set this part aside, note what you tried so the developer can pick it up, and continue with the rest of the task."
	case t.Level >= 3:
		t.Advice = "This is the third time, so the turn is ending. What you tried is in the log for the developer."
	}
	return &t
}

// Unreported returns the trips the developer has not been told about yet.
func Unreported(task []core.Event) []core.Trip {
	var out []core.Trip
	for _, e := range task {
		if e.Kind == "summary" {
			out = nil
		} else if e.Trip != nil {
			out = append(out, *e.Trip)
		}
	}
	return out
}
