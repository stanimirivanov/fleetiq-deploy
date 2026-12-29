package cli_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installedUp(t *testing.T, root, bin string) {
	t.Helper()
	run := func(code int, action string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", action, "fresh"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing"}
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code || strings.Contains(string(out), "synthetic-private") {
			t.Fatalf("%v got %d %s", args, cmd.ProcessState.ExitCode(), out)
		}
		return string(out)
	}
	run(1, "up")
}
