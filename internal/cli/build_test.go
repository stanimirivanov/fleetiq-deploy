package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installedBuild(t *testing.T, root, bin string) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	write := func(name, value string) { must(os.WriteFile(root+"/"+name, []byte(value), 0600)) }
	read := func(name string) string { b, e := os.ReadFile(name); must(e); return string(b) }
	must(os.Mkdir(root+"/local/images", 0700))
	for _, role := range []string{"backend", "edge"} {
		for _, suffix := range []string{"", ".dockerignore"} {
			path := "local/images/" + role + ".Dockerfile" + suffix
			write(path, read("../../"+path))
		}
	}
	run := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", "build"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing", "GIT_DIR=/wrong", "BUILDX_BUILDER=foreign"}
		b, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code {
			t.Fatalf("expected %d, got %d: %s", code, cmd.ProcessState.ExitCode(), b)
		}
		return string(b)
	}
	preview := run(0)
	if !strings.Contains(preview, "original") || !strings.Contains(preview, "unix:///fixture.sock") {
		t.Fatal(preview)
	}
	fields := strings.Fields(preview)
	token := fields[len(fields)-1]
	absent := func(name string) {
		t.Helper()
		if _, e := os.Lstat(root + "/" + name); !os.IsNotExist(e) {
			t.Fatal(name)
		}
	}
	absent(".local/build-intent")
	run(2, "--execute", "invalid")
	run(1, "--recover", token)
	for _, name := range []string{"changed", ".local/sources/ui/ignored.tmp", ".local/images.json"} {
		write(name, "unexpected")
		run(1, "--execute", token)
		must(os.Remove(root + "/" + name))
	}
	must(os.MkdirAll(root+"/.local/instances/test", 0700))
	write(".local/instances/test/restart-state.json", "{}")
	run(1, "--execute", token)
	must(os.Remove(root + "/.local/instances/test/restart-state.json"))
	for _, name := range []string{"local/images/backend.Dockerfile", "local/images/edge.Dockerfile.dockerignore", ".local/sources/platform/file", ".local/sources/ui/.git/HEAD"} {
		data := read(root + "/" + name)
		write(name, data+"x")
		run(1, "--execute", token)
		write(name, data)
	}
	absent("calls")
	absent(".local/build-intent")
	run(0, "--execute", token)
	run(1, "--execute", token)
	run(0, "--recover", token)
}
