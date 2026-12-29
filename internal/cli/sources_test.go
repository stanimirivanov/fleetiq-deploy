package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestInstalledSources(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0077))
	base, err := os.MkdirTemp("/var/tmp", "sources-cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := os.RemoveAll(base); e != nil {
			t.Error(e)
		}
	}()
	root := base + "/deploy"
	cache := root + "/.local/sources"
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	write := func(path string, data []byte) {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(path), 0700))
		must(os.WriteFile(path, data, 0600))
	}
	read := func(path string) []byte { t.Helper(); b, e := os.ReadFile(path); must(e); return b }
	git := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		c.Env = []string{"HOME=" + base, "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin"}
		b, e := c.CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, b)
		}
		return strings.TrimSpace(string(b))
	}
	raw := read("../../local/artifacts.lock.json")
	write(root+"/.gitignore", read("../../.gitignore"))
	git(root, "init", "-q")
	write(cache+"/ux/edit", []byte("legacy"))
	pins := map[string]string{}
	for _, name := range []string{"platform", "ui"} {
		sibling := base + "/fleetiq-" + name
		write(sibling+"/file", []byte(name))
		write(sibling+"/.gitignore", []byte("*.tmp\n"))
		git(sibling, "init", "-q")
		git(sibling, "add", "file", ".gitignore")
		commit := func() {
			git(sibling, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-aqm", "fixture")
		}
		commit()
		pins[name] = git(sibling, "rev-parse", "HEAD")
		git(sibling, "tag", "reviewed")
		write(sibling+"/file", []byte("later"))
		commit()
		must(os.MkdirAll(root+"/target", 0700))
		git(sibling, "bundle", "create", root+"/target/"+name+".bundle", "HEAD", "refs/tags/reviewed")
		write(sibling+"/file", []byte("dirty"))
		marker := []byte("fleetiq-" + name + ".git\",\n      \"commit\": \"")
		i := bytes.Index(raw, marker)
		if i < 0 {
			t.Fatal("missing source")
		}
		copy(raw[i+len(marker):], pins[name])
	}
	write(root+"/local/artifacts.lock.json", raw)
	// Compile a fixture installation with reviewed synthetic pins. Production
	// binaries have no runtime override for the embedded source selection.
	original, e := filepath.Abs("../../local/artifacts.lock.json")
	must(e)
	site, e := filepath.Abs("../restart/site.go")
	must(e)
	if bytes.Count(read(site), []byte("/usr/bin/docker")) != 1 {
		t.Fatal("missing Docker fixture seam")
	}
	write(base+"/site.go", bytes.ReplaceAll(read(site), []byte("/usr/bin/docker"), []byte(base+"/docker")))
	if b, e := exec.Command("go", "build", "-o", base+"/docker", "testdata/docker.go").CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	fake := read(base + "/docker")
	pin := fmt.Sprintf("%x", sha256.Sum256(fake))
	source := read(base + "/site.go")
	start := bytes.Index(source, []byte(`const composeSHA = "`)) + len(`const composeSHA = "`)
	copy(source[start:], pin)
	write(base+"/site.go", source)
	must(os.MkdirAll(base+"/.docker/cli-plugins", 0700))
	must(os.Symlink(base+"/docker", base+"/.docker/cli-plugins/docker-compose"))
	overlay, e := json.Marshal(map[string]any{"Replace": map[string]string{original: root + "/local/artifacts.lock.json", site: base + "/site.go"}})
	must(e)
	write(base+"/overlay.json", overlay)
	bin := base + "/fleetiq-deploy"
	if b, e := exec.Command("go", "build", "-overlay", base+"/overlay.json", "-o", bin, "../../cmd/fleetiq-deploy").CombinedOutput(); e != nil {
		t.Fatalf("%s %v", b, e)
	}
	run := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", "sources"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"GIT_DIR=" + base + "/fleetiq-platform/.git", "GIT_CONFIG_GLOBAL=" + base + "/bad", "PATH=/missing"}
		b, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code {
			t.Fatalf("expected %d, got %d: %s", code, cmd.ProcessState.ExitCode(), b)
		}
		return string(b)
	}
	originalRoot := root
	for _, invalid := range []string{root + "\xff", base + strings.Repeat("/"+strings.Repeat("\x01", 200), 7) + "/deploy"} {
		must(os.MkdirAll(filepath.Dir(invalid), 0700))
		must(os.Rename(root, invalid))
		root = invalid
		run(1)
		must(os.Rename(root, originalRoot))
		root = originalRoot
	}
	plan := strings.Fields(run(0))
	token := plan[len(plan)-1]
	if entries, e := os.ReadDir(cache); e != nil || len(entries) != 1 {
		t.Fatal("preview mutated cache")
	}
	run(2, "--execute", "invalid")
	run(1, "--recover", token)
	write(root+"/local/artifacts.lock.json", append(bytes.Clone(raw), 32))
	run(1, "--execute", token)
	write(root+"/local/artifacts.lock.json", raw)
	ui := root + "/target/ui.bundle"
	originalUI := read(ui)
	write(ui, read(root+"/target/platform.bundle"))
	run(1)
	write(ui, originalUI)
	must(os.Symlink(base+"/fleetiq-platform", cache+"/platform"))
	run(1, "--execute", token)
	must(os.Remove(cache + "/platform"))
	reader, writer, e := os.Pipe()
	must(e)
	must(reader.Close())
	cmd := exec.Command(bin, "local", "sources", "--execute", token)
	cmd.Dir = root
	cmd.Stdout = writer
	cmd.Env = []string{"PATH=/missing", "GIT_DIR=" + base + "/fleetiq-platform/.git"}
	if cmd.Run() == nil {
		t.Fatal("expected interrupted reply")
	}
	must(writer.Close())
	run(0, "--recover", token)
	run(1, "--execute", token)
	run(1)
	write(cache+"/ui/file", []byte("dirty"))
	run(1, "--recover", token)
	write(cache+"/ui/file", []byte("ui"))
	run(0, "--recover", token)
	must(os.Rename(cache+"/ui", cache+"/.prepare/ui"))
	run(1, "--recover", token)
	must(os.Rename(cache+"/.prepare/ui", cache+"/ui"))
	run(0, "--recover", token)
	for name, pin := range pins {
		if git(cache+"/"+name, "rev-parse", "HEAD") != pin || string(read(cache+"/"+name+"/file")) != name || string(read(base+"/fleetiq-"+name+"/file")) != "dirty" {
			t.Fatal("wrong checkout or changed sibling")
		}
	}
	if string(read(cache+"/ux/edit")) != "legacy" {
		t.Fatal("changed legacy ux")
	}
	t.Run("build", func(t *testing.T) { installedBuild(t, root, bin) })
	// Start again in a vacant cache. Approval for the original parent must
	// not authorize a new pair after the parent has moved.
	must(os.Rename(root+"/.local", base+"/retained"))
	run(1, "--execute", token)
	write(root+"/.gitignore", []byte("target/\n.local/sources/ui\n.local/sources/platform\n"))
	run(1)
	write(root+"/.gitignore", read("../../.gitignore"))
	// Escaped path near the approval limit. Newly created parent IDs
	// must not invalidate an otherwise recoverable original plan.
	nested := base + strings.Repeat("/"+strings.Repeat("\x01", 180), 3) + "/" + strings.Repeat("\x01", 36)
	must(os.MkdirAll(filepath.Dir(nested), 0700))
	must(os.Rename(root, nested))
	root = nested
	cache = root + "/.local/sources"
	fresh := strings.Fields(run(0))
	token = fresh[len(fresh)-1]
	if _, e := os.Lstat(root + "/.local"); !os.IsNotExist(e) {
		t.Fatal("preview created state")
	}
	run(0, "--execute", token)
	run(0, "--recover", token)
	for _, name := range []string{"platform", "ui"} {
		if string(read(cache+"/"+name+"/.git/HEAD")) != pins[name]+"\n" || git(cache+"/"+name, "remote", "get-url", "origin") != "https://github.com/stanimirivanov/fleetiq-"+name+".git" {
			t.Fatal("expected detached head and canonical origin")
		}
	}
}
