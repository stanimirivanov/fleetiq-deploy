//go:build composeoffline

package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const simulatorRef = "ghcr.io/stanimirivanov/fleetiq-simulator@sha256:bdb77b9c6e63ea282c0f3cd8fa37213c71f7413fcda37726ea3501ee73a9b977"

func demoInputs(t *testing.T, root, bin string, image *atomic.Value, occupied *atomic.Bool, changeDaemon func()) {
	good := fmt.Sprintf(`{"Id":"sha256:%064d","RepoDigests":[%q],"Os":"linux","Architecture":"amd64","Config":{"User":"65532:65532","Entrypoint":["/usr/local/bin/node","/app/dist/cli.js"],"Labels":{"org.opencontainers.image.source":"https://github.com/stanimirivanov/fleetiq-simulator","org.opencontainers.image.revision":"2cced46e7cbf518683531162543b0786010c77c6","com.fleetiq.source.sha256":"f12cba27f849c5d8c53fa8a1fd767e08f726cacbe0b4200af53844bb4e99c1b7"}}}`, 1, simulatorRef)
	image.Store(good)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	lock, e := os.ReadFile("../../local/artifacts.lock.json")
	must(e)
	pin := root + "/local/artifacts.lock.json"
	must(os.WriteFile(pin, lock, 0600))
	private := filepath.Join(t.TempDir(), "private-component")
	component := []byte("\x00asm\x0d\x00\x01\x00private-canary")
	must(os.WriteFile(private, component, 0600))
	run := func(code int, path string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", "demo-init", "test", path}, args...)...)
		cmd.Env = []string{"HOME=" + root}
		cmd.Dir = root
		b, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code || strings.Contains(string(b), "private-") {
			t.Fatalf("expected %d, got %d %s", code, cmd.ProcessState.ExitCode(), b)
		}
		return string(b)
	}
	first := run(0, private)
	_, token, ok := strings.Cut(strings.TrimSpace(first), "--check ")
	if !ok || len(token) != 64 {
		t.Fatal(first)
	}
	check := func(code int) { t.Helper(); run(code, private, "--check", token) }
	check(0)
	run(2, private, "--execute", token)
	changeDaemon()
	check(1)
	check(0)
	occupied.Store(true)
	run(1, private)
	occupied.Store(false)
	image.Store("")
	run(1, private)
	for _, part := range []string{simulatorRef, "linux", "amd64", "65532:65532", "/app/dist/cli.js", "https://github.com", "2cced46e", "f12cba27", "sha256:0000"} {
		image.Store(strings.Replace(good, part, "wrong", 1))
		run(1, private)
	}
	image.Store(strings.Replace(good, "sha256:0000", "sha256:1000", 1))
	run(0, private)
	check(1)
	image.Store(good)
	check(0)
	must(os.WriteFile(pin, append(lock, ' '), 0600))
	run(1, private)
	must(os.WriteFile(pin, lock, 0600))
	must(os.WriteFile(private, append(component, 'x'), 0600))
	run(0, private)
	check(1)
	must(os.WriteFile(private, []byte("\x00asm\x01\x00\x00\x00"), 0600))
	run(1, private)
	must(os.WriteFile(private, component, 0600))
	check(0)
	must(os.Rename(private, private+".saved"))
	must(os.WriteFile(private, component, 0600))
	check(1)
	must(os.Rename(private+".saved", private))
	check(0)
	must(os.Chmod(private, 0644))
	run(1, private)
	must(os.Chmod(private, 0600))
	must(os.Link(private, private+"2"))
	run(1, private)
	must(os.Remove(private + "2"))
	must(os.Symlink(private, private+"3"))
	run(1, private+"3")
	must(os.WriteFile(root+"/inside", component, 0600))
	run(1, root+"/inside")
	if _, e := os.Lstat(root + "/.local"); !os.IsNotExist(e) {
		t.Fatal("created state")
	}
	for _, leaf := range []string{"demo-identities", "instances"} {
		parent := root + "/.local/" + leaf
		must(os.MkdirAll(parent, 0700))
		must(os.Symlink("missing", parent+"/test"))
		run(1, private)
		must(os.Remove(parent + "/test"))
		must(os.Chmod(parent, 0755))
		run(1, private)
		must(os.Chmod(parent, 0700))
	}
	run(0, private)
}
