//go:build h7

package reporting_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestLive applies the frozen expectations to new observations. The historical
// report revision is never used as the identity of this checkout.
func TestLive(t *testing.T) {
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		b, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	head := git("rev-parse", "HEAD")
	if head != os.Getenv("H7_SHA") || git("status", "--porcelain") != "" {
		t.Fatal("wrong or dirty checkout")
	}
	if runtime.Version() != "go1.27.3" || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || os.Getenv("GOPROXY") != "off" || os.Getenv("GOWORK") != "off" {
		t.Fatal("unexpected build environment")
	}
	fmt.Println("H7 source", head, git("rev-parse", "HEAD^{tree}"), runtime.Version(), runtime.GOOS, runtime.GOARCH)
	for file, want := range map[string]string{
		"docs/engineering-local/reporting/h6/record.json":             "79359d517386598bde06e54dc28c457688119db7eab3fb8307e23ebda29ac491",
		"docs/engineering-local/reporting/h6/results.md":              "98cd148d6c4dfd45f58380afbd7bf86adaa3a3a6d47210b71a498a4db4422f2e",
		"docs/engineering-local/reporting/h6/testdata/report_test.go": "dd9ef1db25829dde2ad2c248e4c6f271a8781e10aaa061053fac263e5e34c8ef",
		"docs/engineering-local/reporting/testdata/refusal_test.go":   "6fb38c692971e18860b4ac40766fc580e33b526e1e64145d63d1909add5671a8",
		"go.mod":                          "16eb03364681c0dd91e11e808ba3a734435b31fc7d8ea206721d797be6a44585",
		"go.sum":                          "7efdc3b008036bdfd2a6514edbac9d79afccd5a676aaf3bbe4f58a09767b6393",
		"tools/manifests/tools.lock.json": "b8ae84e9bc1ccd8ee526c3406a43f1996eb2e69fee0f242aa25d1d12d58807c1",
		".github/workflows/manifest-candidate.yml": "e299c63906905a6029a1b971644ff98b406447660ac50f1c5367467a7e566666",
	} {
		got := fmt.Sprintf("%x", sha256.Sum256(read(t, filepath.Join(root, file))))
		if got != want {
			t.Fatalf("changed input %s", file)
		}
		fmt.Println("H7 input", file, got)
	}
	dir := t.TempDir()
	if !filepath.IsAbs(os.Getenv("FLEETIQ_MANIFEST_TOOLS")) {
		t.Fatal("need the locked manifest tools")
	}
	invoke := func(name string) *exec.Cmd {
		args := []string{"test", "-count=1", "-json"}
		if name == "unavailable" {
			args = append(args, "-skip", "^TestH4$/^canceled$")
		}
		cmd := exec.CommandContext(t.Context(), "go", append(args, "./docs/engineering-local/reporting/testdata")...)
		inject := ""
		if name == "fault" {
			inject = "1"
		}
		cmd.Env = append(os.Environ(), "H4_INJECT="+inject)
		return cmd
	}
	var actual []run
	for _, name := range []string{"complete", "fault", "unavailable", "restored"} {
		cmd := invoke(name)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		events, err := cmd.Output()
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
		code := cmd.ProcessState.ExitCode()
		if (name == "fault" && code != 1) || (name != "fault" && code != 0) {
			t.Fatalf("%s: unexpected exit %d: %s", name, code, stderr.String())
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), events, 0600); err != nil {
			t.Fatal(err)
		}
		states, messages := observe(t, dir, name)
		verdict, gaps := decide(states)
		actual = append(actual, run{Scenario: name, Verdict: verdict, Exit: code, Outcomes: states, Gaps: gaps, Messages: messages})
	}
	// Recheck the human summary, expected messages, missing rows and terminal
	// actions using the same verifier as a local H6 replay.
	t.Setenv("H6_RUNS", dir)
	if !t.Run("reference", TestReport) || t.Failed() {
		return
	}
	for _, r := range actual {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("H7 control", string(data))
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "HEAD") != head {
		t.Fatal("checkout changed")
	}
	fmt.Println("H7 controls verified", head)
}

// Preserve named outcomes without exposing test output, random fixture paths
// or timings. A missing child cannot borrow its parent's result.
func TestProfiles(t *testing.T) {
	dir := os.Getenv("H7_PROFILES")
	if !filepath.IsAbs(dir) {
		t.Fatal("missing profile directory")
	}
	var first []string
	for _, suite := range []string{"root", "race", "native"} {
		stream := json.NewDecoder(bytes.NewReader(read(t, filepath.Join(dir, suite))))
		var rows []string
		count := 0
		for {
			var e struct{ Package, Test, Action string }
			err := stream.Decode(&e)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			switch e.Action {
			case "fail", "build-fail":
				t.Fatalf("%s failed %s %s", suite, e.Package, e.Test)
			case "skip", "pass":
				if e.Test != "" {
					if e.Action == "skip" {
						t.Fatalf("skipped %s %s", e.Package, e.Test)
					}
					count++
				}
				rows = append(rows, e.Package+" "+e.Test+" "+e.Action)
			}
		}
		want := 211
		if suite == "native" {
			want = 90
		}
		slices.Sort(rows)
		if count != want || len(slices.Compact(slices.Clone(rows))) != len(rows) {
			t.Fatalf("%s: got %d names, expected %d unique completions", suite, count, want)
		}
		if suite == "root" {
			first = rows
		}
		if suite == "race" && !slices.Equal(first, rows) {
			t.Fatal("race inventory differs")
		}
		for _, row := range rows {
			fmt.Println("H7 result", suite, row)
		}
		fmt.Printf("H7 inventory %s %d %d %x\n", suite, count, len(rows)-count, sha256.Sum256([]byte(strings.Join(rows, "\n")+"\n")))
	}
}
