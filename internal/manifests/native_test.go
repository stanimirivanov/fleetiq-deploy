package manifests_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func TestNativeInputCustody(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "helm")
	inputs := []manifests.Input{{Name: "helm", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("original"))), MaxBytes: 32}}
	check := func(root string, ok bool) {
		t.Helper()
		set, err := manifests.AcquireNative(t.Context(), root, inputs, 32)
		if err != nil {
			if ok {
				t.Fatal(err)
			}
			return
		}
		defer set.Close()
		if !ok {
			t.Fatal("unreviewed inputs accepted")
		}
		r, err := set.Open("helm")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil || string(b) != "original" {
			t.Fatal("wrong snapshot")
		}
	}
	write := func(data string) {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("original")
	check(dir, true)
	write("changed")
	check(dir, false)
	write("original")
	check(dir, true)
	link := filepath.Join(t.TempDir(), "cache")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	check(link, false)
	if err := os.Rename(file, file+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".saved", file); err != nil {
		t.Fatal(err)
	}
	check(dir, false)
}
