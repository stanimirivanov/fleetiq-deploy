//go:build composeoffline

package cli_test

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Use the installed Docker CLI with a private synthetic context. No Engine
// mutation is expected, even when execution loses its reply.
func TestInstalledInit(t *testing.T) {
	root, e := os.MkdirTemp("/var/tmp", "init-cli-")
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.RemoveAll(root); e != nil {
			t.Error(e)
		}
	}()
	bin := root + "/fleetiq-deploy"
	if b, e := exec.Command("go", "build", "-o", bin, "../../cmd/fleetiq-deploy").CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	file := func(name, value string) {
		path := filepath.Join(root, name)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	template, e := os.ReadFile("../../local/config.example.json")
	if e != nil {
		t.Fatal(e)
	}
	file("local/config.example.json", string(template))
	file(".docker/config.json", `{"currentContext":"fixture"}`)
	file(fmt.Sprintf(".docker/contexts/meta/%x/meta.json", sha256.Sum256([]byte("fixture"))), fmt.Sprintf(`{"Name":"fixture","Endpoints":{"docker":{"Host":"unix://%s/engine.sock"}}}`, root))
	if e := os.Mkdir(root+"/.docker/cli-plugins", 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(os.Getenv("FLEETIQ_TEST_COMPOSE"), root+"/.docker/cli-plugins/docker-compose"); e != nil {
		t.Fatal(e)
	}
	l, e := net.Listen("unix", root+"/engine.sock")
	if e != nil {
		t.Fatal(e)
	}
	var info atomic.Int32
	var changed atomic.Int32
	var inspected atomic.Bool
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			t.Errorf("unexpected mutation")
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/images/"+simulatorRef+"/json") {
			inspected.Store(true)
			fmt.Fprint(w, simulatorImage())
			return
		}
		switch filepath.Base(r.URL.Path) {
		case "_ping":
			w.Header().Set("API-Version", "1.48")
			fmt.Fprint(w, "OK")
		case "info":
			daemon := "original"
			if info.Add(1) == changed.Load() {
				daemon = "other"
			}
			fmt.Fprintf(w, `{"OSType":"linux","ID":"%s"}`, daemon)
		case "networks", "json":
			fmt.Fprint(w, "[]")
		case "volumes":
			fmt.Fprint(w, `{"Volumes":[]}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	run := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", "init", "test"}, args...)...)
		cmd.Env = []string{"HOME=" + root}
		cmd.Dir = root
		b, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code {
			t.Fatalf("expected %d, got %d: %s", code, cmd.ProcessState.ExitCode(), b)
		}
		return string(b)
	}
	first := strings.Fields(run(0))
	token := first[len(first)-1]
	changed.Store(info.Load() + 2)
	run(1, "--execute", token)
	dir := root + "/.local/instances/test"
	if _, e := os.Lstat(dir); !os.IsNotExist(e) {
		t.Fatal("partial publication")
	}
	run(1, "--recover", token)
	// Close the reply channel before dispatch. Publication must survive SIGPIPE.
	reader, writer, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	reader.Close()
	cmd := exec.Command(bin, "local", "init", "test", "--execute", token)
	cmd.Env = []string{"HOME=" + root}
	cmd.Dir = root
	cmd.Stdout = writer
	err := cmd.Run()
	writer.Close()
	if err == nil {
		t.Fatal("expected lost reply")
	}
	run(0, "--recover", token)
	run(1, "--execute", token)
	file(".local/instances/test/restart-state.json", "pending")
	run(1, "--recover", token)
	// Keep the real Docker adapter under the read-only Engine fixture.
	lock, e := os.ReadFile("../../local/artifacts.lock.json")
	if e != nil {
		t.Fatal(e)
	}
	file("local/artifacts.lock.json", string(lock))
	private := filepath.Join(t.TempDir(), "component")
	if e := os.WriteFile(private, []byte("\x00asm\x0d\x00\x01\x00"), 0600); e != nil {
		t.Fatal(e)
	}
	demo := exec.Command(bin, "local", "demo-init", "fresh", private)
	demo.Dir, demo.Env = root, []string{"HOME=" + root}
	if out, _ := demo.CombinedOutput(); demo.ProcessState.ExitCode() != 1 || !inspected.Load() {
		t.Fatalf("expected simulator inspection and missing build refusal: %s", out)
	}
}
