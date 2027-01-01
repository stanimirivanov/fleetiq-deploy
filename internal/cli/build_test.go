package cli_test

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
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
	for _, name := range orphanRecords {
		path := ".local/instances/test/" + name
		write(path, "orphan")
		run(1)
		run(1, "--execute", token)
		absent("calls")
		absent(".local/build-intent")
		must(os.Remove(root + "/" + path))
	}
	write(".local/instances/test/restart-state.json", "{}")
	run(1, "--execute", token)
	must(os.Remove(root + "/.local/instances/test/restart-state.json"))
	for _, name := range []string{"local/images/backend.Dockerfile", "local/images/edge.Dockerfile.dockerignore", ".local/sources/platform/file", ".local/sources/ui/.git/HEAD"} {
		data := read(root + "/" + name)
		write(name, data+"x")
		run(1, "--execute", token)
		write(name, data)
	}
	// Interrupted init leaves private staging beside a later successful init.
	orphan := ".local/instances/.init-123456"
	must(os.Mkdir(root+"/"+orphan, 0700))
	write(orphan+"/canary", "retained")
	clearPadding := padInstance(t, root+"/"+orphan, instanceLimit+1)
	run(1)
	run(1, "--execute", token)
	clearPadding()
	write(orphan+"/cycle-02-restart-state.json", "pending")
	run(1, "--execute", token)
	must(os.Remove(root + "/" + orphan + "/cycle-02-restart-state.json"))
	write(orphan+"/restart-state.json", "pending")
	run(1, "--execute", token)
	must(os.Remove(root + "/" + orphan + "/restart-state.json"))
	must(os.Chmod(root+"/"+orphan, 0755))
	run(1, "--execute", token)
	must(os.Chmod(root+"/"+orphan, 0700))
	if run(0) != preview {
		t.Fatal("orphan changed preview")
	}
	absent("calls")
	absent(".local/build-intent")
	// Reset only this synthetic fixture between independent interruption cases.
	for _, fault := range []string{"dev", "switch"} {
		write(fault, "")
		run(1, "--execute", token)
		must(os.Remove(root + "/" + fault))
		if fault == "switch" {
			must(os.Remove(root + "/changed"))
		}
		run(1, "--recover", token)
		run(1, "--execute", token)
		absent(".local/images.json")
		if strings.Count(read(root+"/calls"), "\n") != 1 {
			t.Fatal("expected only backend submission")
		}
		must(os.Remove(root + "/calls"))
		must(os.Remove(root + "/.local/build-intent"))
	}
	// Lose stdout after publication, then recover without another submission.
	r, w, e := os.Pipe()
	must(e)
	must(r.Close())
	cmd := exec.Command(bin, "local", "build", "--execute", token)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing", "BUILDX_BUILDER=foreign"}
	cmd.Stdout = w
	if cmd.Run() == nil {
		t.Fatal("expected lost reply")
	}
	must(w.Close())
	run(1, "--execute", token)
	for _, name := range orphanRecords {
		path := ".local/instances/test/" + name
		write(path, "orphan")
		run(1, "--recover", token)
		must(os.Remove(root + "/" + path))
	}
	observed := run(0, "--recover", token)
	backend, edge := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	packaging := []string{read(root + "/local/artifacts.lock.json")}
	for _, name := range []string{"backend", "edge"} {
		path := root + "/local/images/" + name + ".Dockerfile"
		packaging = append(packaging, read(path), read(path+".dockerignore"))
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(packaging, "\n"))))
	var inventory map[string]string
	original := read(root + "/.local/images.json")
	must(json.Unmarshal([]byte(original), &inventory))
	if inventory["packaging"] != hash || inventory["backend"] != backend || inventory["edge"] != edge || len(inventory) != 3 || !strings.Contains(observed, backend+" "+edge) {
		t.Fatal(original)
	}
	for _, marker := range []string{"wrong-id", "changed"} {
		write(marker, "")
		run(1, "--recover", token)
		must(os.Remove(root + "/" + marker))
	}
	for _, key := range []string{"com.fleetiq.development", "org.opencontainers.image.revision", "org.opencontainers.image.source", "com.fleetiq.deploy.packaging"} {
		valid := read(root + "/" + edge)
		var labels map[string]string
		must(json.Unmarshal([]byte(valid), &labels))
		labels[key] = ""
		altered, e := json.Marshal(labels)
		must(e)
		write(edge, string(altered))
		run(1, "--recover", token)
		write(edge, valid)
	}
	write(".local/images.json", strings.Replace(original, backend, edge, 1))
	run(1, "--recover", token)
	write(".local/images.json", original)
	if run(0, "--recover", token) != observed {
		t.Fatal("changed receipt")
	}
	if read(root+"/"+orphan+"/canary") != "retained" {
		t.Fatal("changed init staging")
	}
	calls := strings.Split(strings.TrimSpace(read(root+"/calls")), "\n")
	if len(calls) != 2 {
		t.Fatal("replayed build")
	}
	var lock struct {
		Images map[string]string `json:"images"`
	}
	must(json.Unmarshal([]byte(packaging[0]), &lock))
	for i, name := range []string{"backend", "edge"} {
		role := []string{"platform", "ui"}[i]
		pin := strings.TrimSpace(read(root + "/.local/sources/" + role + "/.git/HEAD"))
		args := "--build-arg RUST_IMAGE=" + lock.Images["rust"] + " --build-arg RUNTIME_IMAGE=" + lock.Images["runtime"]
		if i == 1 {
			args = "--build-arg NODE_IMAGE=" + lock.Images["node"] + " --build-arg EDGE_IMAGE=" + lock.Images["edge"] + " --build-arg PNPM_VERSION=12.10.0"
		}
		suffix := " --file local/images/" + name + ".Dockerfile " + args + " --label org.opencontainers.image.revision=" + pin + " --label org.opencontainers.image.source=https://github.com/stanimirivanov/fleetiq-" + role + ".git --label com.fleetiq.deploy.packaging=" + hash + " .local/sources/" + role
		if !strings.HasPrefix(calls[i], "--host unix:///fixture.sock buildx build --builder default --load --quiet --metadata-file ") || !strings.HasSuffix(calls[i], suffix) {
			t.Fatal(calls[i])
		}
	}
	installedUp(t, root, bin)
}
