// Package claude translates between Claude Code hooks and Guardrope.
package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/amragaey/guardrope/internal/core"
)

type payload struct {
	Session   string          `json:"session_id"`
	Agent     string          `json:"agent_id"`
	Cwd       string          `json:"cwd"`
	Event     string          `json:"hook_event_name"`
	Prompt    string          `json:"prompt"`
	Log       string          `json:"transcript_path"`
	Call      string          `json:"tool_use_id"`
	Tool      string          `json:"tool_name"`
	Input     json.RawMessage `json:"tool_input"`
	Response  json.RawMessage `json:"tool_response"`
	Error     string          `json:"error"`
	Interrupt bool            `json:"is_interrupt"`
}

// Parse reads one hook event. ok is false for events Guardrope does not use.
func Parse(raw []byte) (in core.Input, ok bool, err error) {
	var p payload
	if err = json.Unmarshal(raw, &p); err != nil {
		return
	}
	in = core.Input{Session: p.Session, Agent: p.Agent, Project: p.Cwd, Dir: p.Cwd, Call: p.Call}
	if d := os.Getenv("CLAUDE_PROJECT_DIR"); d != "" {
		in.Project = d
	}
	switch p.Event {
	case "UserPromptSubmit":
		// Also sent when a background subagent finishes. That is not the developer.
		if strings.HasPrefix(strings.TrimSpace(p.Prompt), "<task-notification>") {
			return in, false, nil
		}
		in.Kind, in.Prompt = "prompt", p.Prompt
		if len(p.Prompt) < 200 { // "yes, do that" agrees to whatever was just proposed
			in.Context = lastReply(p.Log)
		}
		return in, true, nil
	case "Stop":
		in.Kind = "end"
		return in, true, nil
	case "PostToolBatch":
		in.Kind = "batch"
		return in, true, nil
	case "PreToolUse":
		in.Kind = "before"
	case "PostToolUse":
		in.Kind = "after"
	case "PostToolUseFailure":
		in.Kind, in.Failed, in.Output, in.Ignore = "after", true, p.Error, p.Interrupt
	default:
		return in, false, nil
	}

	var args struct {
		Command    string `json:"command"`
		File       string `json:"file_path"`
		Notebook   string `json:"notebook_path"`
		Background bool   `json:"run_in_background"`
		Old        string `json:"old_string"`
		New        string `json:"new_string"`
		Content    string `json:"content"`
		Edits      []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	_ = json.Unmarshal(p.Input, &args) // other tools have other shapes
	switch p.Tool {
	case "Bash", "PowerShell":
		in.Tool, in.Command = "shell", args.Command
		in.Ignore = in.Ignore || args.Background
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		in.Tool, in.File = "edit", args.File+args.Notebook
		in.Old, in.New = args.Old, args.New+args.Content
		for _, e := range args.Edits {
			in.Old += e.Old + "\n"
			in.New += e.New + "\n"
		}
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet", "ToolSearch":
		in.Tool = "note"
	default:
		in.Tool = "other"
		if strings.HasPrefix(p.Tool, "mcp__") {
			in.Tool = "external"
		}
	}
	if p.Event == "PostToolUse" && in.Tool == "shell" {
		var r struct {
			Stdout, Stderr string
			Interrupted    bool
		}
		if json.Unmarshal(p.Response, &r) == nil {
			in.Output = r.Stdout + "\n" + r.Stderr
			in.Ignore = in.Ignore || r.Interrupted
		}
	}
	return in, true, nil
}

// lastReply returns the agent's latest message from the end of a transcript.
func lastReply(path string) string {
	const tail = 256 << 10
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		_, _ = f.Seek(-tail, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, tail))
	lines := bytes.Split(b, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var l struct {
			Type    string
			Message struct {
				Content []struct{ Type, Text string }
			}
		}
		if json.Unmarshal(lines[i], &l) != nil || l.Type != "assistant" {
			continue
		}
		for _, c := range l.Message.Content {
			if c.Type == "text" {
				return c.Text
			}
		}
	}
	return ""
}

// Deny is the reply that blocks a call and, at level 3, ends the turn.
func Deny(t core.Trip) []byte {
	m := map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": "Guardrope (" + t.Kind + ", " + t.ID + "): " + t.Reason + " " + t.Advice,
	}}
	if t.Level >= 3 {
		m["continue"] = false
		m["stopReason"] = "Guardrope ended the turn after the third trip (" + t.Kind + ", " + t.ID + "): " + t.Reason
	}
	b, _ := json.Marshal(m)
	return b
}

// Message is a reply that only shows text to the developer.
func Message(s string) []byte {
	b, _ := json.Marshal(map[string]string{"systemMessage": s})
	return b
}

// Events lists the hook events to install.
var Events = []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "PostToolBatch", "Stop"}
