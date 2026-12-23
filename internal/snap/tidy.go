package snap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	keepFor  = 7 * 24 * time.Hour  // how far back a rewind can go
	keepIdle = 30 * 24 * time.Hour // when a project nobody works in is forgotten
)

// Tidy removes snapshots older than a week. It always keeps the latest task,
// however old, so the last run can still be undone. The caller holds the lock.
func (s *Store) Tidy(ctx context.Context) error {
	log, err := s.Log()
	if err != nil {
		return err
	}
	cut, old := 0, time.Now().Add(-keepFor)
	for i, e := range log { // cut only where a task starts, so no task loses its beginning
		if e.Kind == "start" && e.Tree != "" && (i == 0 || log[i-1].Time.Before(old)) {
			cut = i
		}
	}
	if cut == 0 {
		return nil
	}
	log = log[cut:]
	if err := s.rewrite(log); err != nil {
		return err
	}

	// One tree that holds every snapshot we keep tells git what is still needed.
	seen := map[string]bool{}
	var all strings.Builder
	for _, e := range log {
		for _, t := range []string{e.Tree, e.Good} {
			if t != "" && !seen[t] {
				seen[t] = true
				all.WriteString("040000 tree " + t + "\t" + t + "\n")
			}
		}
	}
	keep, err := s.git(ctx, []byte(all.String()), "mktree")
	if err != nil {
		return err
	}
	_, err = s.git(ctx, nil, "prune", "--expire=1.hour.ago", strings.TrimSpace(string(keep)))
	return err
}

// rewrite replaces the timeline in one step, so a crash leaves the old or the new one.
func (s *Store) rewrite(log []Entry) error {
	var b bytes.Buffer
	for _, e := range log {
		l, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b.Write(append(l, '\n'))
	}
	tmp := s.logPath() + ".new"
	if err := os.WriteFile(tmp, b.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.logPath())
}

// TidyDue reports whether a day has passed since the last cleanup, and if so
// marks it as done, so parallel sessions don't all start one.
func TidyDue(home string) bool {
	mark := filepath.Join(home, "tidied")
	if st, err := os.Stat(mark); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
		return false
	}
	return os.WriteFile(mark, nil, 0o600) == nil
}

// TidyAll cleans up every project's snapshots.
func TidyAll(ctx context.Context, home string) error {
	dirs, err := filepath.Glob(filepath.Join(home, "snapshots", "*", "log.jsonl"))
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range dirs {
		s := &Store{dir: filepath.Dir(p)}
		s.Root = s.dir // cleanup reads only the store, never the project
		unlock, err := s.Lock(0)
		if err != nil {
			continue // in use; tomorrow will do
		}
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > keepIdle {
			errs = append(errs, os.RemoveAll(s.dir))
		} else {
			errs = append(errs, s.Tidy(ctx))
		}
		unlock()
	}
	return errors.Join(errs...)
}
