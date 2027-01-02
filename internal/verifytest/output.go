// Package verifytest exercises installed verification output with real sinks.
package verifytest

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

// CheckDelivery repeats the same read with broken and restored stdout.
func CheckDelivery(t *testing.T, bin string, code int, args ...string) {
	t.Helper()
	run := func(out *os.File, want int, diagnostic string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = []string{"PATH=", "TMPDIR=" + cmd.Dir}
		var capture, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &capture, &diag
		if out != nil {
			cmd.Stdout = out
		}
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || diag.String() != diagnostic {
			t.Fatalf("%s: want exit %d, got %v stderr %q", args[1], want, err, diag.String())
		}
		return capture.Bytes()
	}
	original := run(nil, code, "")
	if len(original) == 0 {
		t.Fatal("empty capture")
	}
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	for _, sink := range []*os.File{full, w} {
		run(sink, 1, "verification output failed: discard output and recapture from original evidence only\n")
		if !bytes.Equal(original, run(nil, code, "")) {
			t.Fatal("restored verification output changed")
		}
	}
}
