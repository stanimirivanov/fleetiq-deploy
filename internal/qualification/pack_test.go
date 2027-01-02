//go:build native && linux

package qualification

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPackVerifierOutputLoss(t *testing.T) {
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack-verifier")
	verifier := filepath.Join(dir, "verifier")
	helm := filepath.Join(os.Getenv("FLEETIQ_MANIFEST_TOOLS"), "helm")
	for src, bin := range map[string]string{"pack-verifier": pack, "oci-verifier": verifier} {
		build := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", bin, "../../cmd/"+src)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	want, err := os.ReadFile("../../charts/fleetiq-oci-qualification-draft/go-verifier.digest")
	if err != nil {
		t.Fatal(err)
	}
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	reader, pipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		sink *os.File
	}{{"baseline", nil}, {"full", full}, {"broken", pipe}, {"restored", nil}} {
		layout := filepath.Join(dir, tc.name)
		cmd := exec.Command(pack, verifier, helm, layout)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if tc.sink != nil {
			cmd.Stdout = tc.sink
		}
		err := cmd.Run()
		if tc.sink == nil {
			if err != nil || !bytes.Equal(stdout.Bytes(), want) || stderr.Len() != 0 {
				t.Fatalf("%s: %v stdout %q stderr %q", tc.name, err, stdout.Bytes(), stderr.Bytes())
			}
			if tc.name == "baseline" {
				continue
			}
		} else if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || stderr.String() != "pack-verifier: layout complete, digest output failed\n" {
			t.Errorf("%s: %v stderr %q", tc.name, err, stderr.Bytes())
		}
		if out, err := exec.Command("diff", "-r", filepath.Join(dir, "baseline"), layout).CombinedOutput(); err != nil {
			t.Errorf("%s layout: %v %s", tc.name, err, out)
		}
	}
}
