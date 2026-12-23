// Package install adds Guardrope's hooks to a Claude Code settings file and
// removes them again without disturbing anything else in it.
package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/amragaey/guardrope/internal/text"
)

// receipt remembers what the file looked like before installation.
type receipt struct {
	Path       string `json:"path"`
	Existed    bool   `json:"existed"`
	Original   []byte `json:"original"`
	MadeDir    bool   `json:"made_dir"`
	AfterHash  string `json:"after_hash"`
	Executable string `json:"executable"`
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// resolve follows a symlinked settings file, so the link itself survives.
func resolve(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

func receiptPath(home, path string) string {
	return filepath.Join(home, "installs", text.Hash(path)+".json")
}

func loadReceipt(home, path string) *receipt {
	var r receipt
	b, err := os.ReadFile(receiptPath(home, path))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

// Install adds one hook per event. Running it again updates it in place.
func Install(home, path, exe string, events []string) error {
	path = resolve(path)
	current, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	r := &receipt{Path: path, Existed: existed, Original: current}
	base := current
	if old := loadReceipt(home, path); old != nil && existed {
		if old.AfterHash == sum(current) {
			r, base = old, old.Original // unchanged since the last install: keep the true original
		} else if base, _, err = strip(current); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		} else {
			r.Original = base
		}
	}
	root, err := parseObject(base)
	if err != nil {
		return fmt.Errorf("%s is not valid JSON, so it was left alone: %w", path, err)
	}
	hooks := &object{}
	if v, ok := root.get("hooks"); ok {
		if hooks, err = parseObject(v); err != nil {
			return fmt.Errorf("\"hooks\" in %s has an unexpected shape, so the file was left alone: %w", path, err)
		}
	}
	for _, ev := range events {
		var groups []json.RawMessage
		if v, ok := hooks.get(ev); ok {
			if err := json.Unmarshal(v, &groups); err != nil {
				return fmt.Errorf("hooks.%s in %s has an unexpected shape, so the file was left alone: %w", ev, path, err)
			}
		}
		entry, _ := marshal(map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": exe, "args": []string{"hook"}, "timeout": 5, "onFailure": "continue",
		}}})
		all, _ := marshal(append(groups, entry))
		hooks.set(ev, all)
	}
	root.set("hooks", hooks.bytes())
	var out bytes.Buffer
	if err := json.Indent(&out, root.bytes(), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	r.AfterHash, r.Executable = sum(out.Bytes()), exe

	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		r.MadeDir = true
	}
	b, _ := json.Marshal(r)
	if err := write(receiptPath(home, path), b, 0o600); err != nil { // receipt first: a crash must not lose the original
		return err
	}
	return write(path, out.Bytes(), 0o644)
}

// Uninstall restores the original bytes if nobody edited the file since, and
// otherwise removes only Guardrope's entries. exact reports which happened.
func Uninstall(home, path string) (found, exact bool, err error) {
	path = resolve(path)
	current, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	r := loadReceipt(home, path)
	if r != nil && r.AfterHash == sum(current) {
		if r.Existed {
			err = write(path, r.Original, 0o644)
		} else if err = os.Remove(path); err == nil && r.MadeDir {
			_ = os.Remove(filepath.Dir(path)) // succeeds only when empty
		}
		if err == nil {
			err = os.Remove(receiptPath(home, path))
		}
		return true, true, err
	}
	out, n, err := strip(current)
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", path, err)
	}
	if n > 0 {
		if err := write(path, out, 0o644); err != nil {
			return true, false, err
		}
	}
	if r != nil {
		_ = os.Remove(receiptPath(home, path))
	}
	return n > 0, false, nil
}

// Installed reports how many of our hooks the file holds.
func Installed(path string) int {
	b, err := os.ReadFile(resolve(path))
	if err != nil {
		return 0
	}
	_, n, _ := strip(b)
	return n
}

func ours(h json.RawMessage) bool {
	var x struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	return json.Unmarshal(h, &x) == nil && filepath.Base(x.Command) == "guardrope" && len(x.Args) == 1 && x.Args[0] == "hook"
}

// strip removes our hooks, and any containers left empty by doing so.
func strip(b []byte) ([]byte, int, error) {
	root, err := parseObject(b)
	if err != nil {
		return nil, 0, err
	}
	v, ok := root.get("hooks")
	if !ok {
		return b, 0, nil
	}
	hooks, err := parseObject(v)
	if err != nil {
		return b, 0, nil // not a shape we wrote
	}
	removed := 0
	for _, ev := range append([]string(nil), hooks.keys...) {
		raw, _ := hooks.get(ev)
		var groups, kept []json.RawMessage
		if json.Unmarshal(raw, &groups) != nil {
			continue
		}
		before := removed
		for _, g := range groups {
			group, err := parseObject(g)
			var list, keep []json.RawMessage
			if err == nil {
				if hv, ok := group.get("hooks"); ok {
					_ = json.Unmarshal(hv, &list)
				}
			}
			for _, h := range list {
				if ours(h) {
					removed++
				} else {
					keep = append(keep, h)
				}
			}
			if len(keep) == len(list) {
				kept = append(kept, g)
			} else if len(keep) > 0 {
				kb, _ := marshal(keep)
				group.set("hooks", kb)
				kept = append(kept, group.bytes())
			}
		}
		if removed == before {
			continue
		}
		if len(kept) == 0 {
			hooks.del(ev)
		} else {
			kb, _ := marshal(kept)
			hooks.set(ev, kb)
		}
	}
	if removed == 0 {
		return b, 0, nil
	}
	if len(hooks.keys) == 0 {
		root.del("hooks")
	} else {
		root.set("hooks", hooks.bytes())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, root.bytes(), "", "  "); err != nil {
		return nil, 0, err
	}
	out.WriteByte('\n')
	return out.Bytes(), removed, nil
}

// write replaces a file in one step and keeps its permissions.
func write(path string, b []byte, mode os.FileMode) error {
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".guardrope-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // keep characters such as && readable
	err := e.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

// object is a JSON object that keeps key order and leaves values untouched.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseObject(b []byte) (*object, error) {
	o := &object{}
	if len(bytes.TrimSpace(b)) == 0 {
		return o, nil
	}
	if !json.Valid(b) {
		var v any
		return nil, json.Unmarshal(b, &v)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("expected a JSON object")
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o.set(k.(string), v)
	}
	return o, nil
}

func (o *object) get(k string) (json.RawMessage, bool) { v, ok := o.vals[k]; return v, ok }

func (o *object) set(k string, v json.RawMessage) {
	if o.vals == nil {
		o.vals = map[string]json.RawMessage{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *object) del(k string) {
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o *object) bytes() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}
