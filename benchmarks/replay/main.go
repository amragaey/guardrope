// Command replay runs past Claude Code sessions through Guardrope's detectors
// and counts what they would have blocked. It reads local transcripts, sends
// nothing anywhere, and prints totals only, unless -show is given.
//
//	go run ./benchmarks/replay [-show] [-skip text] [folder]
//
// What it can't see: edits you made by hand (they make blocking less likely),
// and what the agent would have done after a block. Each trip counts once.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/amragaey/guardrope/internal/claude"
	"github.com/amragaey/guardrope/internal/core"
	"github.com/amragaey/guardrope/internal/detect"
	"github.com/amragaey/guardrope/internal/text"
)

type line struct {
	Type      string `json:"type"`
	Meta      bool   `json:"isMeta"`
	Sidechain bool   `json:"isSidechain"`
	Cwd       string `json:"cwd"`
	UUID      string `json:"uuid"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result json.RawMessage `json:"toolUseResult"`
}

type block struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	For     string          `json:"tool_use_id"`
	IsError bool            `json:"is_error"`
	Content json.RawMessage `json:"content"`
}

func main() {
	show := flag.Bool("show", false, "print each trip, including commands")
	skip := flag.String("skip", "", "leave out sessions whose path contains this")
	flag.Parse()
	root := flag.Arg(0)
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, ".claude", "projects")
	}
	os.Unsetenv("CLAUDE_PROJECT_DIR")

	sessions, tasks, calls, stopped := 0, 0, 0, 0
	kinds, seen := map[string]int{}, map[string]bool{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") || (*skip != "" && strings.Contains(p, *skip)) {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		var task []core.Event
		pending := map[string]block{}
		used, tripped := false, false
		begin := func() {
			if used {
				tasks++
			}
			if tripped {
				stopped++
			}
			task, used, tripped = nil, false, false
		}
		before := originals(p)
		var topics, made []string
		known := map[string]bool{}
		said := ""
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 256<<20)
		any := false
		for sc.Scan() {
			var l line
			if json.Unmarshal(sc.Bytes(), &l) != nil || (l.UUID != "" && seen[l.UUID]) {
				continue // resumed sessions repeat earlier lines
			}
			seen[l.UUID] = true
			var blocks []block
			if json.Unmarshal(l.Message.Content, &blocks) != nil {
				var s string
				if json.Unmarshal(l.Message.Content, &s) == nil {
					blocks = []block{{Type: "text", Text: s}}
				}
			}
			for _, b := range blocks {
				switch {
				case l.Type == "user" && b.Type == "text" && !l.Meta && !l.Sidechain:
					if in, ok := event("UserPromptSubmit", l, b, nil); ok && in.Kind == "prompt" {
						begin()
						ts := text.Topics(in.Prompt)
						if len(in.Prompt) < 200 {
							ts = append(ts, text.Topics(said)...)
						}
						topics = append(topics, ts...)
						task = append(task, core.Event{Kind: "prompt", Topics: topics, Made: made})
						topics = slices.DeleteFunc(slices.Clone(topics), func(t string) bool { return t == text.Repeat })
					}
				case l.Type == "assistant" && b.Type == "text":
					said = b.Text
				case l.Type == "assistant" && b.Type == "tool_use":
					in, ok := event("PreToolUse", l, b, nil)
					if !ok {
						continue
					}
					calls++
					used, any = true, true
					pending[b.ID] = b
					targets(&in, before[b.ID])
					// A file first seen as something the agent writes is taken to be its own.
					in.Targets = slices.DeleteFunc(in.Targets, func(t core.Target) bool {
						first := !known[t.Path] && !t.Deleted && in.Tool == "shell"
						if first {
							in.Made = append(in.Made, t.Path)
						}
						known[t.Path] = true
						return first
					})
					if len(in.Made) > 0 {
						made = append(made, in.Made...)
						task = append(task, core.Event{Kind: "made", Made: in.Made})
					}
					if t := detect.Before(in, task, nil); t != nil {
						task = append(task, core.Event{Kind: "trip", Trip: t})
						kinds[t.Kind]++
						tripped = true
						if *show {
							fmt.Printf("%s\n  %s: %s\n", p, t.Kind, t.Reason)
						}
					}
				case l.Type == "user" && b.Type == "tool_result":
					use, ok := pending[b.For]
					if !ok {
						continue
					}
					name := "PostToolUse"
					if b.IsError {
						name = "PostToolUseFailure"
					}
					if in, ok := event(name, l, use, &b); ok && !in.Ignore {
						task = append(task, detect.Describe(in))
					}
				}
			}
		}
		begin()
		if any {
			sessions++
		}
		return nil
	})

	fmt.Printf("%d sessions, %d tasks with tool calls, %d tool calls\n", sessions, tasks, calls)
	fmt.Printf("tasks interrupted: %d", stopped)
	if tasks > 0 {
		fmt.Printf(" (%.1f%%)", 100*float64(stopped)/float64(tasks))
	}
	fmt.Println()
	var names []string
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		fmt.Printf("  %s: %d\n", k, kinds[k])
	}
}

// originals finds what each edited file held before the edit. Files that a call
// created are missing from the result.
func originals(path string) map[string]string {
	out := map[string]string{}
	b, _ := os.ReadFile(path)
	for _, raw := range bytes.Split(b, []byte("\n")) {
		var l line
		var bs []block
		var r struct {
			Original *string `json:"originalFile"`
		}
		if json.Unmarshal(raw, &l) != nil || l.Type != "user" || json.Unmarshal(l.Message.Content, &bs) != nil ||
			json.Unmarshal(l.Result, &r) != nil || r.Original == nil {
			continue
		}
		for _, b := range bs {
			out[b.For] = *r.Original
		}
	}
	return out
}

// targets lists the files a call changes or creates.
func targets(in *core.Input, original string) {
	if in.Tool == "edit" {
		if in.Old == "" && original == "" {
			in.Made = []string{in.File}
			return
		}
		if in.Old == "" {
			in.Old = original
		}
		in.Targets = []core.Target{{Path: in.File}}
		return
	}
	if in.Tool == "shell" {
		for _, t := range text.Targets(in.Command) {
			p := t.Path
			if !filepath.IsAbs(p) {
				p = filepath.Join(in.Dir, p)
			}
			in.Targets = append(in.Targets, core.Target{Path: p, Deleted: t.Deleted})
		}
	}
}

// event rebuilds the hook event Claude Code would have sent.
func event(name string, l line, b block, result *block) (core.Input, bool) {
	m := map[string]any{"hook_event_name": name, "session_id": "replay", "cwd": l.Cwd, "prompt": b.Text,
		"tool_use_id": b.ID, "tool_name": b.Name, "tool_input": b.Input}
	if result != nil {
		var s string
		if json.Unmarshal(result.Content, &s) != nil {
			var parts []block
			_ = json.Unmarshal(result.Content, &parts)
			for _, p := range parts {
				s += p.Text + "\n"
			}
		}
		m["error"] = s
		m["tool_response"] = map[string]any{"stdout": s}
		if len(l.Result) > 0 && l.Result[0] == '{' {
			m["tool_response"] = l.Result
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return core.Input{}, false
	}
	in, ok, err := claude.Parse(raw)
	return in, ok && err == nil
}
