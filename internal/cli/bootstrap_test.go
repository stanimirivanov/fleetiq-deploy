package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installedBootstrap(t *testing.T, edge *testEdge, root, bin string, run func(int, string, ...string) string) string {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := root + "/.local/instances/fresh/"
	path := dir + "bootstrap.json"
	write := func(data string) { must(os.WriteFile(path, []byte(data), 0600)) }
	const valid = `{"actorId":"synthetic-private-actor","authority":"development-oidc","subject":"synthetic-private-sub"}`
	run(1, "bootstrap")
	for _, bad := range []string{
		strings.Replace(valid, "development", "wrong", 1),
		strings.Replace(valid, "synthetic-private-sub", " ", 1),
		strings.Replace(valid, "synthetic-private-sub", `line\nbreak`, 1),
		strings.Replace(valid, "{", `{"actorId":"second",`, 1),
		strings.Replace(valid, "{", `{"extra":true,`, 1),
	} {
		write(bad)
		run(1, "bootstrap")
	}
	write(valid)
	preview := run(0, "bootstrap")
	fields := strings.Fields(preview)
	token := fields[len(fields)-1]
	must(os.Chmod(path, 0644))
	run(1, "bootstrap", "--execute", token)
	must(os.Chmod(path, 0600))
	changed := strings.Replace(valid, "-sub", "-other", 1)
	write(changed)
	run(1, "bootstrap", "--execute", token)
	write(valid)
	for _, fault := range []string{"foreign", "consumer", "endpoint", "replaced", "oidc"} {
		must(os.WriteFile(root+"/"+fault, nil, 0600))
		run(1, "bootstrap", "--execute", token)
		must(os.Remove(root + "/" + fault))
	}
	edge.unhealthy.Store(true)
	run(1, "bootstrap", "--execute", token)
	edge.unhealthy.Store(false)
	run(1, "bootstrap", "--recover", token)
	if run(0, "bootstrap") != preview {
		t.Fatal("preview not restored")
	}
	if _, e := os.Lstat(root + "/bootstrapped"); !os.IsNotExist(e) {
		t.Fatal("unexpected dispatch")
	}

	// Independent synthetic failure cases. Reset only the fixture between trials.
	for _, fault := range []string{"already", "lost"} {
		must(os.WriteFile(root+"/"+fault, nil, 0600))
		run(1, "bootstrap", "--execute", token)
		must(os.Remove(root + "/" + fault))
		run(1, "bootstrap", "--recover", token)
		run(1, "bootstrap", "--execute", token)
		for _, action := range []string{"restart", "down", "up", "trust"} {
			run(1, action)
		}
		must(os.Remove(dir + "bootstrap-intent"))
		must(os.Remove(root + "/bootstrapped"))
	}
	r, w, e := os.Pipe()
	must(e)
	must(r.Close())
	cmd := exec.Command(bin, "local", "bootstrap", "fresh", "--execute", token)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing"}
	cmd.Stdout = w
	if cmd.Run() == nil {
		t.Fatal("expected lost CLI reply")
	}
	must(w.Close())
	run(0, "bootstrap", "--recover", token)
	write(changed)
	run(1, "bootstrap")
	run(1, "bootstrap", "--recover", token)
	write(valid)
	run(0, "bootstrap", "--execute", token)
	fields = strings.Fields(run(0, "bootstrap"))
	observe := fields[len(fields)-1]
	for _, name := range []string{"bootstrap-intent", "bootstrap-result"} {
		must(os.Rename(dir+name, root+"/"+name))
	}
	run(1, "bootstrap", "--execute", observe)
	for _, name := range []string{"bootstrap-intent", "bootstrap-result"} {
		must(os.Rename(root+"/"+name, dir+name))
	}
	run(0, "bootstrap", "--execute", observe)
	calls, e := os.ReadFile(root + "/bootstrapped")
	must(e)
	if string(calls) != "b" {
		t.Fatal("bootstrap replay")
	}
	for _, name := range []string{"bootstrap-intent", "bootstrap-result"} {
		data, e := os.ReadFile(dir + name)
		must(e)
		if strings.Contains(string(data), "synthetic-private") {
			t.Fatal("private identifier in evidence")
		}
		must(os.Rename(dir+name, root+"/saved-record"))
		run(1, "bootstrap")
		run(1, "restart")
		run(1, "down")
		must(os.Rename(root+"/saved-record", dir+name))
	}
	return token
}
