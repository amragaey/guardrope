package snap

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/amragaey/guardrope/internal/text"
)

// quickCall is short enough that a hand edit during it is very unlikely.
const quickCall = 2 * time.Second

// running returns the calls that have started but not finished.
func running(log []Entry) map[string]Entry {
	open := map[string]Entry{}
	for _, e := range log {
		switch e.Kind {
		case "open":
			open[e.Session+e.Call] = e
		case "close":
			delete(open, e.Session+e.Call)
		case "batch", "start": // everything from that agent has ended, including calls that were refused
			for k, o := range open {
				if o.Session == e.Session && (o.Agent == e.Agent || e.Kind == "start") {
					delete(open, k)
				}
			}
		}
	}
	for k, o := range open {
		if time.Since(o.Time) > time.Hour {
			delete(open, k)
		}
	}
	return open
}

// Busy reports whether an agent is in the middle of something.
func Busy(log []Entry) bool { return len(running(log)) > 0 }

// attribute decides who made a change seen at entry e. When it can't tell, it
// says Unclear, and Rewind leaves the file alone.
func attribute(e Entry, log []Entry, gap bool, root string) func(path string) string {
	open := running(log)
	var own *Entry
	if e.Kind == "close" {
		if o, ok := open[e.Session+e.Call]; ok {
			own = &o
			delete(open, e.Session+e.Call)
		}
	}
	return func(path string) string {
		if gap {
			return Unclear // a snapshot was missed, so changes are mixed together
		}
		quick := own != nil && time.Since(own.Time) <= quickCall
		if own != nil && !e.Failed && touches(*own, path, root) && (own.Tool == "edit" || quick) {
			return Agent
		}
		if own != nil && own.Tool != "edit" && text.WritesTo(e.Script, path) {
			return Agent
		}
		unsure := own != nil && own.Tool != "edit" && !quick
		for _, o := range open {
			if touches(o, path, root) {
				if time.Since(o.Time) <= quickCall {
					return Agent
				}
				unsure = true // it may have been refused, and the developer did it instead
			}
			unsure = unsure || o.Tool != "edit"
		}
		switch {
		case unsure:
			return Unclear
		case own != nil && own.Tool != "edit":
			return Agent
		}
		return You
	}
}

// touches reports whether a call names the file.
func touches(o Entry, path, root string) bool {
	if o.Tool == "edit" {
		return (&Store{Root: root}).inside(o.File) == path
	}
	name := filepath.Base(path)
	return len(name) >= 4 && strings.Contains(o.Command, name)
}
