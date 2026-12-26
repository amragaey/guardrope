package test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDemoBlocksRewindsAndLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	home, tmp := t.TempDir(), t.TempDir()
	c := exec.Command(bin, "demo")
	c.Env = append(os.Environ(), "HOME="+home, "TMPDIR="+tmp, "GUARDROPE_HOME="+home+"/own")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"Guardrope (test tampering", "Going back to the last good state", "  prices.reduce((sum, p) => sum + p, 0);", "// Ask Sam about VAT."} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, d := range []string{home, tmp} {
		if left, _ := os.ReadDir(d); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}
