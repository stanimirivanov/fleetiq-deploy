//go:build native

package manifests_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/verifytest"
)

// Use the public command grammar with a fresh installation and an empty cwd.
// The byte contract covers the full sensor inventory including phase digests.
func TestInstalledManifestCommand(t *testing.T) {
	install := t.TempDir()
	binary := filepath.Join(install, "fleetiq-deploy")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly", "-o", binary, "../../cmd/fleetiq-deploy")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	cache := filepath.Join(install, "manifest-tools")
	if err := os.Rename(copyCache(t, os.Getenv("FLEETIQ_MANIFEST_TOOLS")), cache); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	scratch := t.TempDir()
	check := func(valid bool) {
		t.Helper()
		// Every native invocation requires a new private tool directory. Watch
		// creation events even for directories removed before the process exits.
		fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
		if err != nil {
			t.Fatal(err)
		}
		defer syscall.Close(fd)
		if _, err := syscall.InotifyAddWatch(fd, scratch, syscall.IN_CREATE); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), binary, "verify", "manifests")
		cmd.Dir = cwd
		cmd.Env = []string{"TMPDIR=" + scratch, "HOME=" + cwd, "PATH="}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err = cmd.Run()
		buf := make([]byte, 65536)
		n, readErr := syscall.Read(fd, buf)
		if readErr != nil && !errors.Is(readErr, syscall.EAGAIN) {
			t.Fatal(readErr)
		}
		staged := n > 0 && bytes.Contains(buf[:n], []byte("fleetiq-manifest-tools-"))
		if valid {
			if err != nil || !staged || stderr.Len() != 0 || fmt.Sprintf("%x", sha256.Sum256(stdout.Bytes())) != "2b1adf3b39ba081ac9882e219f9b3fe6466f3013b75698fbf1daae8078e5adc7" {
				t.Fatalf("installed verification: %v %s %s", err, stderr.String(), stdout.String())
			}
		} else {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || stdout.Len() != 0 || staged || stderr.String() != "manifest verification incomplete reviewed manifest input set unavailable\n" {
				t.Fatalf("unexpected admission result: %v %s", err, stderr.String())
			}
		}
		for _, dir := range []string{scratch, cwd} {
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatal("unexpected installed command residue", err)
			}
		}
	}
	check(true)
	verifytest.CheckDelivery(t, binary, 0, "verify", "manifests")
	for _, tc := range []struct{ name, input string }{
		{"helm", "altered"}, {"schemas/namespace_v1.json", "{}"},
		{"schemas/namespace_v1.json", `{"$ref":"https://invalid.invalid/schema"}`},
		{"helm", ""}, {"schemas/namespace_v1.json", ""},
	} {
		path := filepath.Join(cache, tc.name)
		saved := filepath.Join(install, "original")
		if err := os.Rename(path, saved); err != nil {
			t.Fatal(err)
		}
		var err error
		if tc.input == "" {
			err = os.Symlink(saved, path)
		} else {
			err = os.WriteFile(path, []byte(tc.input), 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := os.Rename(saved, path); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
}
