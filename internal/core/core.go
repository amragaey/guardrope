// Package core holds the types shared by adapters, detectors and the log.
// Nothing here knows about a particular coding agent.
package core

import "time"

// Input is one moment in a run, translated from an agent's own event format.
type Input struct {
	Kind    string // "prompt", "before", "after", "batch" (a set of parallel calls ended), "end"
	Call    string // identifies one tool call
	Session string
	Agent   string // empty for the main agent, set for subagents
	Project string
	Dir     string // where relative paths start
	Prompt  string
	Context string // what the agent said just before a short reply
	Tool    string // "shell", "edit", "external" (may do anything), "note"
	// (bookkeeping only) or "other" (changes no files)
	Command string
	File    string
	Old     string // the text an edit replaces
	New     string // and what it puts there
	Targets []Target
	Made    []string // sensitive files this call creates
	Output  string
	Failed  bool // the tool itself reported failure
	Ignore  bool // interrupted or backgrounded: the outcome is unknown
}

// Target is an existing file that a call is about to change.
type Target struct {
	Path    string
	Deleted bool
}

// Event is one line of the session log.
type Event struct {
	Kind    string    `json:"k"` // "prompt", "call", "outside" (files changed between calls), "trip", "touched", "summary"
	Time    time.Time `json:"t"`
	Agent   string    `json:"a,omitempty"`
	Project string    `json:"p,omitempty"`
	Tool    string    `json:"tool,omitempty"`
	Command string    `json:"cmd,omitempty"`   // hash of the exact command
	Check   string    `json:"check,omitempty"` // hash of the command without output filters
	Label   string    `json:"label,omitempty"` // short text for people
	Failed  bool      `json:"fail,omitempty"`
	Error   string    `json:"err,omitempty"` // hash of the normalised error
	Excerpt string    `json:"line,omitempty"`
	Changed bool      `json:"chg,omitempty"`     // the call edited files
	Tests   bool      `json:"tests,omitempty"`   // the check runs tests
	Topics  []string  `json:"topics,omitempty"`  // sensitive things the developer has brought up
	Made    []string  `json:"made,omitempty"`    // sensitive files the agent created itself
	Touched []string  `json:"touched,omitempty"` // CI and lock files the agent set out to change
	Trip    *Trip     `json:"trip,omitempty"`
}

// Trip is a decision to block one call.
type Trip struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Key    string `json:"key"` // what repeats: used for escalation and allow
	Level  int    `json:"level"`
	Reason string `json:"reason"` // one sentence, for people
	Advice string `json:"advice"` // for the agent
}
