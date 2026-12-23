// Package store keeps append-only logs under ~/.guardrope.
// Hooks run in parallel, so nothing here reads a file and writes it back.
package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/amragaey/guardrope/internal/core"
)

// MaxErrors is how many internal errors a session may have before Guardrope
// switches itself off for that session.
const MaxErrors = 3

type Store struct{ dir string }

func Open() (*Store, error) {
	dir := os.Getenv("GUARDROPE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, ".guardrope")
	}
	for _, d := range []string{"sessions", "errors", "installs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{dir}, nil
}

func (s *Store) Dir() string { return s.dir }

var unsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func (s *Store) path(kind, session, ext string) string {
	if session == "" {
		session = "unknown"
	}
	return filepath.Join(s.dir, kind, unsafe.ReplaceAllString(session, "_")+ext)
}

func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n')) // one write call, so parallel lines stay whole
	return errors.Join(err, f.Close())
}

func (s *Store) Append(session string, e core.Event) error {
	e.Time = time.Now().UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return appendLine(s.path("sessions", session, ".jsonl"), b)
}

func parse(b []byte) []core.Event {
	var out []core.Event
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e core.Event
		if json.Unmarshal(sc.Bytes(), &e) == nil { // skip a torn line rather than fail
			out = append(out, e)
		}
	}
	return out
}

// Task returns the events since the developer's last message.
func (s *Store) Task(session string) ([]core.Event, error) {
	b, err := os.ReadFile(s.path("sessions", session, ".jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if i := bytes.LastIndex(b, []byte("\n{\"k\":\"prompt\"")); i >= 0 {
		b = b[i+1:]
	}
	return parse(b), nil
}

// Entry is an event together with the session it came from.
type Entry struct {
	Session string
	core.Event
}

// Trips returns every recorded trip, oldest first.
func (s *Store) Trips() ([]Entry, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, "sessions", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, e := range parse(b) {
			if e.Trip != nil {
				out = append(out, Entry{strings.TrimSuffix(filepath.Base(f), ".jsonl"), e})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// Allow records the developer's decision to permit what a trip blocked.
func (s *Store) Allow(session, key, id string) error {
	b, _ := json.Marshal(map[string]string{"key": key, "id": id})
	return appendLine(s.path("sessions", session, ".allow"), b)
}

// Allowed returns the allowed keys and trip ids of a session.
func (s *Store) Allowed(session string) map[string]bool {
	out := map[string]bool{}
	b, _ := os.ReadFile(s.path("sessions", session, ".allow"))
	for _, l := range bytes.Split(b, []byte("\n")) {
		var a struct{ Key, ID string }
		if json.Unmarshal(l, &a) == nil {
			out[a.Key], out[a.ID] = true, true
		}
	}
	return out
}

func (s *Store) LogError(session string, err any) {
	line := strings.ReplaceAll(fmt.Sprintf("%s %v", time.Now().UTC().Format(time.RFC3339), err), "\n", " | ")
	_ = appendLine(s.path("errors", session, ".log"), []byte(line))
}

func (s *Store) Errors(session string) int {
	b, _ := os.ReadFile(s.path("errors", session, ".log"))
	return bytes.Count(b, []byte("\n"))
}

// OffNote marks that the developer was told Guardrope is off for a session.
const OffNote = "switched off for this session"

func (s *Store) ToldOff(session string) bool {
	b, _ := os.ReadFile(s.path("errors", session, ".log"))
	return bytes.Contains(b, []byte(OffNote))
}
