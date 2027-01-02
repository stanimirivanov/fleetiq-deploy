//go:build linux && migrationoffline

package release_test

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Observe the installed process and descendants from outside. A report,
// even one restored byte for byte, cannot establish absence of sends.
const traceCalls = "%network,execve,execveat,write,writev,pwrite64,pwritev,pwritev2,open,openat,openat2,creat,rename,renameat,renameat2,unlink,unlinkat,truncate,ftruncate,mkdir,mkdirat,rmdir,link,linkat,symlink,symlinkat,sendfile,copy_file_range,splice,io_uring_setup"

var runtimeWakeup = regexp.MustCompile(`^write\([0-9]+<(anon_inode:\[eventfd\]>|\{eventfd-count=)`)

func cleanTrace(raw string, failed bool) bool {
	launches, outputs, diagnostics := 0, 0, 0
	for line := range strings.Lines(raw) {
		call := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(call, "--- SIG"):
		case strings.HasPrefix(call, "execve("):
			launches++
		case strings.HasPrefix(call, "openat(") || strings.HasPrefix(call, "open("):
			if !strings.Contains(call, "O_RDONLY") || strings.Contains(call, "O_CREAT") || strings.Contains(call, "O_TRUNC") {
				return false
			}
		case strings.HasPrefix(call, "write(1<pipe:"):
			outputs++
			if strings.Contains(call, "EPIPE") != failed {
				return false
			}
		case failed && strings.HasPrefix(call, "write(2<pipe:"):
			diagnostics++
		case runtimeWakeup.MatchString(call):
		default:
			return false
		}
	}
	return launches == 1 && outputs == 1 && (diagnostics == 1) == failed
}

func snapshot(t *testing.T, dir string) []byte {
	t.Helper()
	files, err := os.ReadDir(dir)
	must(err)
	sums := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		must(err)
		sums[f.Name()] = sum(b)
	}
	return encode(sums)
}

func TestMigrationEffects(t *testing.T) {
	bin := installMigration(t)
	binary, err := os.ReadFile(bin)
	must(err)
	t.Log("installed SHA-256", sum(binary))
	m := migrationFixture(t.TempDir(), "scoped-database", true)
	t.Logf("synthetic inputs=%s", encode(obj{
		"request": m.request, "intent": m.intent, "observations": m.observations,
	}))
	for _, mode := range []string{"attended", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			run := func(code int, state string) []byte {
				t.Helper()
				before := snapshot(t, m.dir)
				trace := filepath.Join(t.TempDir(), "trace")
				// Separate thread logs avoid interleaved unfinished syscalls.
				cmd := exec.Command("strace", "-qq", "-ff", "-yy", "-s", "0", "-e", "trace="+traceCalls, "-o", trace, bin,
					"verify", "migration", mode, m.dir, m.reviewPin, m.intentPin, m.observationPin)
				cmd.Dir = t.TempDir()
				cmd.Env = []string{}
				var diag bytes.Buffer
				cmd.Stderr = &diag
				var output bytes.Buffer
				cmd.Stdout = &output
				wantDiagnostic := ""
				if code == 1 {
					r, w, err := os.Pipe()
					must(err)
					must(r.Close())
					defer w.Close()
					cmd.Stdout = w
					wantDiagnostic = "verification output failed: discard output and recapture from original evidence only\n"
				}
				err := cmd.Run()
				report := output.Bytes()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || diag.String() != wantDiagnostic {
					t.Fatal(err, diag.String())
				}
				var got obj
				if code != 1 && (json.Unmarshal(report, &got) != nil || got["state"] != state || got["mode"] != mode || got["observationsDigest"] != m.observationPin ||
					(got["proposal"] != nil) != (code == 0)) {
					t.Fatal("unexpected report", string(report))
				}
				logs, err := filepath.Glob(trace + ".*")
				must(err)
				var raw []byte
				for _, log := range logs {
					part, err := os.ReadFile(log)
					must(err)
					raw = append(raw, part...)
				}
				if !cleanTrace(string(raw), code == 1) || !bytes.Equal(before, snapshot(t, m.dir)) {
					t.Fatal("effect or incomplete trace", string(raw))
				}
				// The same final bytes with a concealed dispatch must fail the witness.
				for _, call := range []string{"sendto(9, ..., 1, 0, NULL, 0) = 1", "write(5</private/ledger>, ..., 1) = 1"} {
					if cleanTrace(string(raw)+call+"\n", code == 1) {
						t.Fatal("missed effect", call)
					}
				}
				t.Logf("sends=0 commits=0 %s", bytes.TrimSpace(report))
				return report
			}
			original := run(0, "matching")
			run(1, "")
			if !bytes.Equal(original, run(0, "matching")) {
				t.Fatal("delivery restoration")
			}
			for _, key := range []string{"database", "dataPVC", "walPVC", "ledger"} {
				var altered obj
				must(json.Unmarshal(encode(m.observations), &altered))
				if key == "ledger" {
					delete(altered, "ledger")
					m.observationPin = m.write("observations.json", encode(altered))
					held := run(3, "inconclusive")
					run(1, "")
					if !bytes.Equal(held, run(3, "inconclusive")) {
						t.Fatal("hold restoration")
					}
				} else {
					altered["storage"].(obj)[key] = "changed"
					m.observationPin = m.write("observations.json", encode(altered))
					run(3, "conflicting")
				}
				m.sealEvidence()
				if !bytes.Equal(original, run(0, "matching")) {
					t.Fatal("restoration", key)
				}
			}
		})
	}
}
