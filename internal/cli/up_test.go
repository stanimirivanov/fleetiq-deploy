package cli_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installedUp(t *testing.T, root, bin string) {
	t.Helper()
	run := func(code int, action string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", action, "fresh"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing"}
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code || strings.Contains(string(out), "synthetic-private") {
			t.Fatalf("%s %v got %d %s", action, args, cmd.ProcessState.ExitCode(), out)
		}
		return string(out)
	}
	run(1, "up")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	write := func(name, value string) { must(os.WriteFile(root+"/"+name, []byte(value), 0600)) }
	read := func(name string) string { b, e := os.ReadFile(root + "/" + name); must(e); return string(b) }
	for _, name := range []string{"config.example.json", "compose.yaml", "backend-entrypoint.sh", "healthcheck.sh", "Caddyfile"} {
		data, e := os.ReadFile("../../local/" + name)
		must(e)
		write("local/"+name, string(data))
	}
	token := func(output string) string { f := strings.Fields(output); return f[len(f)-1] }
	t.Run("demo", func(t *testing.T) { demoInputs(t, root, bin) })
	initToken := token(run(0, "init"))
	run(0, "init", "--execute", initToken)
	const dir = ".local/instances/fresh/"
	receipt := read(dir + "init-state.json")
	write(dir+"init-state.json", receipt[:64])
	run(0, "init", "--recover", initToken)
	run(1, "up")
	config := strings.Replace(read("local/config.example.json"), "example.invalid", "example.org", 1)
	write(dir+"config.json", config)
	run(1, "up")
	write(dir+"oidc-client-secret", "synthetic-private")
	run(1, "up")
	write(dir+"init-state.json", receipt)
	for _, port := range []string{":90000", ":0", ":"} {
		write(dir+"config.json", strings.Replace(config, "example.org", "example.org"+port, 1))
		run(1, "up")
	}
	write(dir+"config.json", config)
	preview := run(0, "up")
	if !strings.Contains(preview, "127.0.0.1:58443") {
		t.Fatal(preview)
	}
	plan := token(preview)
	for _, file := range []string{"changed", "wrong-id", "foreign", dir + "restart-state.json", dir + "overlay.json"} {
		write(file, "bad")
		run(1, "up", "--execute", plan)
		must(os.Remove(root + "/" + file))
	}
	for _, file := range []string{".local/build-result", ".local/images.json", dir + "init-state.json", "local/Caddyfile"} {
		original := read(file)
		write(file, "bad")
		run(1, "up", "--execute", plan)
		write(file, original)
	}
	write(dir+"config.json", strings.Replace(config, "58443", "58444", 1))
	run(1, "up", "--execute", plan)
	write(dir+"config.json", config)
	for _, name := range []string{"started", dir + "up-intent", dir + "applied-compose.json"} {
		if _, e := os.Lstat(root + "/" + name); !os.IsNotExist(e) {
			t.Fatal(name)
		}
	}
	write("lost", "")
	run(1, "up", "--execute", plan)
	if strings.Contains(read(dir+"applied-compose.json"), "synthetic-private") {
		t.Fatal("secret in recipe")
	}
	run(1, "up", "--execute", plan)
	run(1, "trust")
	if !strings.Contains(run(1, "restart"), "up unresolved") {
		t.Fatal("restart not fenced")
	}
	for _, fault := range []string{"endpoint", "missing", "consumer", "partial", "unhealthy", "external", "alternate", "overlay", "exposed", "foreign", "oidc"} {
		write(fault, "")
		run(1, "up", "--recover", plan)
		must(os.Remove(root + "/" + fault))
	}
	run(0, "up", "--recover", plan)
	write("replaced", "")
	run(1, "up", "--recover", plan)
	must(os.Remove(root + "/replaced"))
	run(0, "up", "--recover", plan)
	if read("started") != "up" || read(".local/instances/.init-123456/canary") != "retained" {
		t.Fatal("replay or changed staging")
	}
	write(dir+"database-password", strings.Repeat("a", 64))
	run(1, "up", "--recover", plan)
	// Preserve the interrupted fixture and exercise a separate clean start.
	must(os.Rename(root+"/"+dir, root+"/previous"))
	must(os.Rename(root+"/started", root+"/previous/started"))
	must(os.Remove(root + "/lost"))
	run(0, "init", "--execute", token(run(0, "init")))
	write(dir+"oidc-client-secret", "synthetic-private")
	write(dir+"config.json", config)
	run(0, "up", "--execute", token(run(0, "up")))
	installedDown(t, root, run, false)
	must(os.Rename(root+"/"+dir, root+"/removed"))
	must(os.Rename(root+"/started", root+"/removed/started"))
	must(os.Rename(root+"/stopped", root+"/removed/stopped"))
	run(0, "init", "--execute", token(run(0, "init")))
	write(dir+"oidc-client-secret", "synthetic-private")
	edge := newEdge(t)
	if edge.port == "55027" { // Reserve the synthetic pipeline port.
		edge = newEdge(t)
	}
	config = strings.Replace(config, "58443", edge.port, 1)
	write(dir+"config.json", config)
	fresh := token(run(0, "up"))
	run(1, "up", "--execute", plan)
	run(0, "up", "--execute", fresh)
	run(0, "up", "--recover", fresh)
	installedTrust(t, edge, root, bin, run)
	approval := installedBootstrap(t, edge, root, bin, run)
	installedDown(t, root, run, true)
	run(1, "up")
	write(dir+"config.json", config)
	write(dir+"oidc-client-secret", "synthetic-private")
	remove := func(file string) { must(os.Remove(root + "/" + file)) }
	remove("unhealthy")
	ca, original := read(dir+"root-ca.crt"), read(dir+"up-applied.json")
	retained := token(run(0, "up"))
	write(dir+"config.json", strings.Replace(config, "example.org", "other.org", 1))
	run(1, "up")
	write(dir+"config.json", config)
	// A replacement with matching labels and a coherent build receipt still
	// does not belong to the stopped installation.
	pair, result := read(".local/images.json"), read(".local/build-result")
	for _, digit := range []string{"a", "b"} {
		old, newID := "sha256:"+strings.Repeat(digit, 64), "sha256:"+strings.Repeat("7", 64)
		write(newID, read(old))
		changed := strings.Replace(pair, old, newID, 1)
		write(".local/images.json", changed)
		write(".local/build-result", fmt.Sprintf("%x", sha256.Sum256([]byte(read(".local/build-intent")+changed))))
		run(1, "up")
		run(1, "up", "--execute", retained)
		write(".local/images.json", pair)
		write(".local/build-result", result)
		remove(newID)
		if token(run(0, "up")) != retained {
			t.Fatal("image restoration")
		}
	}
	for _, key := range []string{"down-result", "down-intent", "up-applied.json", "root-ca.crt", "restart-state.json"} {
		saved := read(dir + key)
		write(dir+key, "invalid")
		run(1, "up")
		run(1, "up", "--execute", retained)
		write(dir+key, saved)
	}
	write(dir+"cycle-02-up-intent", "gap")
	run(1, "up")
	remove(dir + "cycle-02-up-intent")
	run(1, "up", "--execute", fresh)
	for _, fault := range []string{"changed", "foreign", "consumer", "leftover", "list-error", "replaced", "alternate", "wrong-id", "collision-container", "collision-network", "collision-volume"} {
		write(fault, "")
		run(1, "up")
		run(1, "up", "--execute", retained)
		remove(fault)
	}
	run(1, "up", "--execute", retained)
	run(1, "restart")
	run(1, "down")
	run(1, "up", "--execute", retained)
	remove("lost")
	for _, fault := range []string{"old-service", "old-network", "consumer", "replaced", "endpoint", "unhealthy"} {
		write(fault, "")
		run(1, "up", "--recover", retained)
		remove(fault)
	}
	edge.unhealthy.Store(true)
	run(1, "up", "--recover", retained)
	edge.unhealthy.Store(false)
	run(0, "up", "--recover", retained)
	run(1, "bootstrap", "--execute", approval)
	run(0, "bootstrap", "--execute", token(run(0, "bootstrap")))
	if read("bootstrapped") != "b" {
		t.Fatal("retained replay")
	}
	run(0, "restart", "--execute", token(run(0, "restart")))
	run(0, "down", "--execute", token(run(0, "down")))
	run(1, "up", "--execute", retained)
	next := token(run(0, "up"))
	run(0, "up", "--execute", next)
	run(0, "up", "--recover", next)
	run(1, "up", "--recover", retained)
	run(0, "restart")
	run(0, "down")
	if ca != read(dir+"root-ca.crt") || original != read(dir+"up-applied.json") {
		t.Fatal("changed prior evidence")
	}
	if read("started") != "upupup" {
		t.Fatal("unexpected clean dispatch count")
	}
	installedArchive(t, root, run)
	installedPipeline(t, root, edge.port, run)
	installedAnalytics(t, root, run)
}

func installedDown(t *testing.T, root string, run func(int, string, ...string) string, lost bool) {
	t.Helper()
	dir := root + "/.local/instances/fresh/"
	write := func(path, value string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	remove := func(path string) {
		t.Helper()
		if e := os.Remove(path); e != nil {
			t.Fatal(e)
		}
	}
	write(dir+"config.json", "broken")
	write(dir+"oidc-client-secret", "")
	write(root+"/unhealthy", "")
	preview := run(0, "down")
	if !strings.Contains(preview, "fixture") || !strings.Contains(preview, "database and certificates") || strings.Contains(read(dir+"up-applied.json"), "synthetic-private") {
		t.Fatal(preview)
	}
	fields := strings.Fields(preview)
	token := fields[len(fields)-1]
	if !lost {
		run(0, "down", "--execute", token)
		remove(root + "/unhealthy")
		return
	}
	run(1, "down", "--recover", token)
	run(1, "down", "--execute", strings.Repeat("a", 64))
	for _, fault := range []string{"changed", "drift", "foreign", "endpoint", "consumer", "overlay", "partial", "replaced", "oidc", "external", "alternate", ".local/instances/fresh/overlay.json"} {
		path := root + "/" + fault
		write(path, "")
		run(1, "down", "--execute", token)
		remove(path)
	}
	for _, file := range []string{"up-applied.json", "up-intent", "up-result", "applied-compose.json", "restart-state.json", "init-state.json"} {
		path := dir + file
		orig := read(path)
		write(path, "bad")
		run(1, "down", "--execute", token)
		write(path, orig)
	}
	for _, path := range []string{root + "/stopped", dir + "down-intent"} {
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			t.Fatal(path)
		}
	}
	if run(0, "down") != preview {
		t.Fatal("preview not restored")
	}
	write(root+"/lost", "")
	run(1, "down", "--execute", token)
	run(1, "down", "--execute", token)
	run(1, "down", "--recover", strings.Repeat("b", 64))
	if !strings.Contains(run(1, "restart"), "down recorded") {
		t.Fatal("restart not fenced")
	}
	for _, fault := range []string{"changed", "foreign", "consumer", "replaced", "leftover", "list-error"} {
		path := root + "/" + fault
		write(path, "")
		run(1, "down", "--recover", token)
		remove(path)
	}
	run(0, "down", "--recover", token)
	run(0, "down", "--recover", token)
	if read(root+"/stopped") != "down" || read(dir+"config.json") != "broken" || read(dir+"root-ca.crt") == "" {
		t.Fatal("replay or changed settings")
	}
}
