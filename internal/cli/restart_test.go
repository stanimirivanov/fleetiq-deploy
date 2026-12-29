package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstalledRestartRefusals(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fleetiq-deploy")
	if b, e := exec.Command("go", "build", "-o", bin, "../../cmd/fleetiq-deploy").CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	for _, test := range []struct {
		args []string
		code int
	}{
		{[]string{"development"}, 1},
		{[]string{"development", "--execute"}, 2},
		{[]string{"../other"}, 2},
		{[]string{"development", "--recover", "wrong"}, 2},
	} {
		cmd := exec.Command(bin, append([]string{"local", "restart"}, test.args...)...)
		cmd.Env = []string{"HOME=" + dir}
		cmd.Dir = dir
		if out, e := cmd.Output(); e == nil || cmd.ProcessState.ExitCode() != test.code || len(out) != 0 {
			t.Fatalf("%v %v %q", test.args, e, out)
		}
	}
	if _, e := os.Stat(filepath.Join(dir, ".local")); !os.IsNotExist(e) {
		t.Fatal("created instance")
	}
}
