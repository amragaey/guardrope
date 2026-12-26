package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Odd spacing, key order, escapes and existing hooks must all survive.
const existing = "{\n    \"permissions\": {\"allow\": [\"Bash(npm test && echo ok)\"]},\n  \"model\":\"opus\",\n\t\"hooks\": {\"PreToolUse\": [{\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"./mine.sh <in >out\"}]}],\n  \"SessionStart\": []},\n \"big\": 12345678901234567890, \"u\": \"\\u00e9\" }"

func settings(t *testing.T, content string) (*run, string) {
	r := newRun(t)
	p := filepath.Join(r.project, ".claude", "settings.local.json")
	if content != "" {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return r, p
}

func get(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallRefusesWhereItCannotWork(t *testing.T) {
	t.Parallel()
	home, project, tools := t.TempDir(), t.TempDir(), t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	if err := os.WriteFile(filepath.Join(tools, "git"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ dir, path, want string }{
		"home folder":    {home, os.Getenv("PATH"), "your project"},
		"git is missing": {project, tools, "needs Git"},
	} {
		cmd := exec.Command(bin, "install")
		cmd.Dir, cmd.Env = c.dir, []string{"HOME=" + home, "PATH=" + c.path, "GUARDROPE_HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.want) {
			t.Errorf("%s: %v, %s", name, err, out)
		}
		if _, err := os.Stat(filepath.Join(c.dir, ".claude")); err == nil {
			t.Errorf("%s: settings were changed", name)
		}
	}
}

func TestInstallKeepsAndUninstallRestoresExactly(t *testing.T) {
	r, p := settings(t, existing)
	r.cli("install")
	got := get(t, p)
	for _, want := range []string{"npm test && echo ok", "./mine.sh <in >out", "12345678901234567890", `\u00e9`, "PostToolUseFailure", bin} {
		if !strings.Contains(got, want) {
			t.Errorf("after install, %q is missing", want)
		}
	}
	if !strings.Contains(r.cli("status"), "Installed") {
		t.Error("status")
	}
	r.cli("install") // twice must not duplicate
	if n := strings.Count(get(t, p), bin); n != 6 {
		t.Errorf("%d hooks after installing twice", n)
	}
	r.cli("uninstall")
	if get(t, p) != existing {
		t.Errorf("not restored exactly:\n%s", get(t, p))
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o640 {
		t.Errorf("permissions changed to %v", st.Mode())
	}
}

func TestUninstallLeavesNoTraceWhenThereWasNoFile(t *testing.T) {
	r, p := settings(t, "")
	r.cli("install")
	r.cli("uninstall")
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Error(".claude was left behind")
	}
}

func TestUninstallKeepsLaterEdits(t *testing.T) {
	r, p := settings(t, existing)
	r.cli("install")
	os.WriteFile(p, []byte(strings.Replace(get(t, p), `"opus"`, `"sonnet"`, 1)), 0o640)
	r.cli("install") // reinstalling after an edit must not lose it either
	os.WriteFile(p, []byte(strings.Replace(get(t, p), `12345678901234567890`, `7`, 1)), 0o640)
	r.cli("uninstall")
	got := get(t, p)
	if strings.Contains(got, bin) {
		t.Error("a Guardrope hook was left behind")
	}
	for _, want := range []string{`"sonnet"`, `"big": 7`, "./mine.sh <in >out", `"SessionStart": []`} {
		if !strings.Contains(got, want) {
			t.Errorf("%q was lost:\n%s", want, got)
		}
	}
}

func TestInstallLeavesInvalidSettingsAlone(t *testing.T) {
	for _, bad := range []string{"{ // comment\n}", "[]", `{"hooks": []}`, `{"hooks": {"Stop": {}}}`} {
		r, p := settings(t, bad)
		if out, err := r.try("install"); err == nil {
			t.Errorf("%s: install should fail, said %s", bad, out)
		}
		if get(t, p) != bad {
			t.Errorf("%s: the file was changed", bad)
		}
	}
}

func TestInstallFollowsSymlink(t *testing.T) {
	r, p := settings(t, existing)
	target := filepath.Join(t.TempDir(), "real.json")
	os.Rename(p, target)
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	r.cli("install")
	if st, _ := os.Lstat(p); st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	r.cli("uninstall")
	if get(t, target) != existing {
		t.Error("the target was not restored")
	}
}
