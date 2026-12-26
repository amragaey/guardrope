// Package snap records the state of a project's files without touching the
// project: objects, index and log all live under ~/.guardrope.
package snap

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// File is one entry of a snapshot. An empty Hash means the file is absent.
type File struct{ Mode, Hash string }

// Change is a file that differs between two snapshots.
type Change struct {
	Path     string
	Old, New File
}

// environ drops inherited GIT_ variables, which could redirect our commands.
func environ(extra ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			env = append(env, v)
		}
	}
	return append(env, append(extra, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")...)
}

func output(c *exec.Cmd) ([]byte, error) {
	var errb bytes.Buffer
	c.Stderr = &errb
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", c.Args[1], err, strings.TrimSpace(errb.String()))
	}
	return out, nil
}

// projectGit runs a read-only command against the project's own repository.
func projectGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir, c.Env = root, environ()
	return output(c)
}

// git runs a command against our store, with the project as its work tree.
func (s *Store) git(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir, c.Env = s.Root, environ("GIT_DIR="+s.gitDir(), "GIT_WORK_TREE="+s.Root)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	return output(c)
}

func split(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func join(paths []string) []byte { return []byte(strings.Join(paths, "\x00") + "\x00") }

// Diff lists the files that differ between two snapshots.
func (s *Store) Diff(ctx context.Context, from, to string) ([]Change, error) {
	if from == to {
		return nil, nil
	}
	b, err := s.git(ctx, nil, "diff-tree", "-r", "-z", "--raw", "--no-renames", from, to)
	if err != nil {
		return nil, err
	}
	f := split(b)
	var out []Change
	for i := 0; i+1 < len(f); i += 2 {
		m := strings.Fields(strings.TrimPrefix(f[i], ":"))
		if len(m) != 5 {
			return nil, fmt.Errorf("unexpected diff line %q", f[i])
		}
		c := Change{Path: f[i+1], Old: File{m[0], m[2]}, New: File{m[1], m[3]}}
		if m[0] == "000000" {
			c.Old = File{}
		}
		if m[1] == "000000" {
			c.New = File{}
		}
		out = append(out, c)
	}
	return out, nil
}

// Files looks up paths in a snapshot. Paths it doesn't hold get an empty File.
func (s *Store) Files(ctx context.Context, tree string, paths []string) (map[string]File, error) {
	out := map[string]File{}
	if len(paths) == 0 {
		return out, nil
	}
	b, err := s.git(ctx, nil, append([]string{"--literal-pathspecs", "ls-tree", "-r", "-z", "--full-tree", tree, "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	for _, l := range split(b) {
		meta, path, _ := strings.Cut(l, "\t")
		if f := strings.Fields(meta); len(f) == 3 {
			out[path] = File{f[0], f[2]}
		}
	}
	return out, nil
}

// Blobs loads file contents. It fails unless every one is readable, so a
// restore never starts with something missing.
func (s *Store) Blobs(ctx context.Context, hashes []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(hashes) == 0 {
		return out, nil
	}
	b, err := s.git(ctx, []byte(strings.Join(hashes, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(bytes.NewReader(b))
	for range hashes {
		head, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		f := strings.Fields(head)
		if len(f) != 3 || f[1] != "blob" {
			return nil, fmt.Errorf("a stored file is missing: %s", strings.TrimSpace(head))
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, err
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		if _, err := r.Discard(1); err != nil {
			return nil, err
		}
		out[f[0]] = data
	}
	return out, nil
}

// Merge applies the change base->theirs to ours. ok is false on a conflict or
// when the content can't be merged as text.
func (s *Store) Merge(ctx context.Context, ours, base, theirs []byte) (merged []byte, ok bool, err error) {
	dir, err := os.MkdirTemp(s.dir, "merge")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	args := []string{"merge-file", "-p"}
	for i, b := range [][]byte{ours, base, theirs} {
		p := dir + "/" + strconv.Itoa(i)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return nil, false, err
		}
		args = append(args, p)
	}
	out, err := s.git(ctx, nil, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 { // conflicts, or binary content
		return nil, false, nil
	}
	return out, err == nil, err
}

// HashOf fingerprints content the way the store does, for comparison with the
// hash `like`.
func HashOf(content []byte, like string) string {
	head := []byte("blob " + strconv.Itoa(len(content)) + "\x00")
	if len(like) == 64 {
		h := sha256.Sum256(append(head, content...))
		return hex.EncodeToString(h[:])
	}
	h := sha1.Sum(append(head, content...))
	return hex.EncodeToString(h[:])
}
