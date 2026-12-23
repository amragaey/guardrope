package snap

import (
	"path/filepath"
	"strings"
	"time"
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
		if own != nil && touches(*own, path, root) {
			return Agent
		}
		shell := false
		for _, o := range open {
			if touches(o, path, root) {
				return Agent
			}
			shell = shell || o.Tool != "edit"
		}
		if own != nil && own.Tool != "edit" {
			if !shell && time.Since(own.Time) <= quickCall {
				return Agent
			}
			return Unclear
		}
		if shell {
			return Unclear
		}
		return You
	}
}

// touches reports whether a call names the file.
func touches(o Entry, path, root string) bool {
	if o.Tool == "edit" {
		f := o.File
		if d, err := filepath.EvalSymlinks(filepath.Dir(f)); err == nil {
			f = filepath.Join(d, filepath.Base(f))
		}
		return f == filepath.Join(root, path)
	}
	name := filepath.Base(path)
	return len(name) >= 4 && strings.Contains(o.Command, name)
}
