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

const simulatorRef = "ghcr.io/stanimirivanov/fleetiq-simulator@sha256:bdb77b9c6e63ea282c0f3cd8fa37213c71f7413fcda37726ea3501ee73a9b977"

func simulatorImage() string {
	return fmt.Sprintf(`{"Id":"sha256:%064d","RepoDigests":[%q],"Os":"linux","Architecture":"amd64","Config":{"User":"65532:65532","Entrypoint":["/usr/local/bin/node","/app/dist/cli.js"],"Labels":{"org.opencontainers.image.source":"https://github.com/stanimirivanov/fleetiq-simulator","org.opencontainers.image.revision":"2cced46e7cbf518683531162543b0786010c77c6","com.fleetiq.source.sha256":"f12cba27f849c5d8c53fa8a1fd767e08f726cacbe0b4200af53844bb4e99c1b7"}}}`, 1, simulatorRef)
}
func demoInputs(t *testing.T, root, bin string) {
	good := simulatorImage()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	lock, e := os.ReadFile(root + "/local/artifacts.lock.json")
	must(e)
	pin := root + "/local/artifacts.lock.json"
	setImage := func(s string) { must(os.WriteFile(root+"/simulator", []byte(s), 0600)) }
	setImage(good)
	private := filepath.Join(t.TempDir(), "private-component")
	component := []byte("\x00asm\x0d\x00\x01\x00private-canary")
	must(os.WriteFile(private, component, 0600))
	run := func(code int, path string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"local", "demo-init", "fresh", path}, args...)...)
		cmd.Env = []string{"HOME=" + filepath.Dir(root)}
		cmd.Dir = root
		b, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code || strings.Contains(string(b), "private-") || strings.Contains(string(b), "100000000000009") || strings.Contains(string(b), "1700000000000") {
			t.Fatalf("expected %d, got %d %s", code, cmd.ProcessState.ExitCode(), b)
		}
		return string(b)
	}
	read := func(name string) string {
		t.Helper()
		b, e := os.ReadFile(root + "/" + name)
		must(e)
		return string(b)
	}
	write := func(name, value string) { t.Helper(); must(os.WriteFile(root+"/"+name, []byte(value), 0600)) }
	must(os.Mkdir(root+"/local/demo", 0700))
	identity, e := os.ReadFile("../../local/demo/identity.yaml")
	must(e)
	write("local/demo/identity.yaml", string(identity))
	must(os.Mkdir(root+"/local/pipeline", 0700))
	for _, name := range []string{"local/pipeline/compose.yaml", "local/demo/compose.yaml"} {
		data, err := os.ReadFile("../../" + name)
		must(err)
		write(name, string(data))
	}
	calls := read("calls")
	model, err := os.ReadFile("testdata/demo.json")
	must(err)
	write("demo-model", string(model))
	first := run(0, private)
	wantInputs := fmt.Sprintf("simulator-config %x simulator-identities %x --check ", sha256.Sum256(simulatorFixture(t, "config")), sha256.Sum256(simulatorFixture(t, "identities")))
	_, token, ok := strings.Cut(strings.TrimSpace(first), "--check ")
	if !ok || len(token) != 64 {
		t.Fatal(first)
	}
	check := func(code int) { t.Helper(); run(code, private, "--check", token) }
	originalBin := bin
	for _, name := range []string{"config", "identities"} {
		bin = simulatorVariant(t, originalBin, name, false)
		run(1, private)
		check(1)
		bin = simulatorVariant(t, originalBin, name, true)
		other := run(0, private)
		check(1)
		_, otherToken, ok := strings.Cut(strings.TrimSpace(other), "--check ")
		if !ok {
			t.Fatal("missing variant token")
		}
		run(0, private, "--check", otherToken)
		bin = originalBin
		run(1, private, "--check", otherToken)
		if run(0, private, "--check", token) != first {
			t.Fatal("simulator restoration changed preview")
		}
	}
	for _, edit := range [][2]string{
		{`"simulator"`, `"extra"`}, {simulatorRef, "foreign"}, {"demo-send", "default"},
		{"createDemoIssuer", "private-canary"}, {"https://issuer.fleetiq.test:59443", "https://foreign.test"},
		{"127.0.0.1", "0.0.0.0"}, {"/offline/demo-inputs", "/"}, {"no-new-privileges:true", "no-new-privileges:false"},
		{"device-ingress", "host"}, {`"read_only": true`, `"read_only": false`},
	} {
		changed := strings.Replace(string(model), edit[0], edit[1], 1)
		if changed == string(model) {
			t.Fatal(edit[0])
		}
		write("demo-model", changed)
		run(1, private)
		check(1)
	}
	write("demo-model", string(model))
	if run(0, private) != first {
		t.Fatal("model restoration changed preview")
	}
	check(0)
	files := []string{"local/compose.yaml", "local/pipeline/compose.yaml", "local/demo/compose.yaml"}
	originals := make(map[string]string)
	for _, name := range files {
		originals[name] = read(name)
		write(name, originals[name]+"# private-canary\n")
	}
	for _, name := range files {
		run(1, private)
		check(1)
		write(name, originals[name])
	}
	check(0)
	const topology = "local/demo/identity.yaml"
	for _, part := range []string{"schemaVersion: 1", "issuer.fleetiq", "58443", "/auth/callback"} {
		write(topology, strings.Replace(string(identity), part, "private-canary", 1))
		run(1, private)
		check(1)
		write(topology, string(identity))
		check(0)
	}
	for _, name := range append(files, "local/demo/identity.yaml", "local/Caddyfile") {
		saved := read(name)
		must(os.Rename(root+"/"+name, root+"/"+name+".saved"))
		run(1, private)
		must(os.Symlink(root+"/"+name+".saved", root+"/"+name))
		check(1)
		must(os.Rename(root+"/"+name+".saved", root+"/"+name))
		write(name, saved+"# private-canary\n")
		run(1, private)
		check(1)
		write(name, saved)
		check(0)
	}
	const public = "issuer https://issuer.fleetiq.test:59443 browser https://fleet.fleetiq.test:58443 callback https://fleet.fleetiq.test:58443/api/v1/auth/callback " +
		"identity b3a85794b29266e1014eb596e02971c1d1bd5c5fd89a1000b581831c0bb62d12 caddy 01b640c7c4fd1717e756f5f72650ac1cdbb81485afd96aeeb98a967ee28639fe " +
		"compose-base 444ca7ab715f5126854637181462ddf36180b7cb098357932bab1a4ee7179fbc " +
		"compose-pipeline 8eb123885bc5b1a4fa7316f31bccb76b6d37f901ccf399621ccf15a09d0df20a " +
		"compose-demo 91a318879e99b4f19d332380ee53f69a06931594b446a444125039ba67745c69 model aac4d591272f810f7a8875a50160550da1ab8719eaf6f8432575d3c864c061f5 "
	if !strings.Contains(first, public+wantInputs+token) {
		t.Fatal(first)
	}
	result := root + "/.local/build-result"
	must(os.Rename(result, result+".saved"))
	run(1, private)
	must(os.Rename(result+".saved", result))
	backend, edge := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	if !strings.Contains(first, "backend "+backend+" edge "+edge+" packaging ") {
		t.Fatal(first)
	}
	for _, name := range []string{".local/build-intent", ".local/images.json", "local/images/backend.Dockerfile", ".local/sources/ui/file"} {
		saved := read(name)
		write(name, saved+" ")
		run(1, private)
		write(name, saved)
		check(0)
	}
	for _, id := range []string{backend, edge} {
		saved := read(id)
		write(id, `{"com.fleetiq.development":"",`+saved[1:])
		run(1, private)
		write(id, strings.Replace(saved, "https://github.com", "foreign", 1))
		run(1, private)
		write(id, saved)
		check(0)
	}
	// A second valid result for the same plan needs a fresh preview.
	const inventory = ".local/images.json"
	const receipt = ".local/build-result"
	original, proof := read(inventory), read(receipt)
	other := "sha256:" + strings.Repeat("7", 64)
	write(other, read(edge))
	for _, replacement := range []string{original + " ", strings.Replace(original, edge, other, 1)} {
		write(inventory, replacement)
		write(receipt, fmt.Sprintf("%x", sha256.Sum256([]byte(read(".local/build-intent")+replacement))))
		run(0, private)
		check(1)
	}
	write(inventory, original)
	write(receipt, proof)
	check(0)
	// Vacancy and simulator on a foreign daemon, then the original build target.
	write("changed", "")
	write("switch-demo", "")
	run(1, private)
	must(os.Remove(root + "/switch-demo"))
	check(0)
	run(2, private, "--execute", token)
	must(os.WriteFile(root+"/changed", nil, 0600))
	check(1)
	must(os.Remove(root + "/changed"))
	check(0)
	must(os.WriteFile(root+"/foreign", nil, 0600))
	run(1, private)
	must(os.Remove(root + "/foreign"))
	setImage("")
	run(1, private)
	for _, part := range []string{simulatorRef, "linux", "amd64", "65532:65532", "/app/dist/cli.js", "https://github.com", "2cced46e", "f12cba27", "sha256:0000"} {
		setImage(strings.Replace(good, part, "wrong", 1))
		run(1, private)
	}
	setImage(strings.Replace(good, "sha256:0000", "sha256:1000", 1))
	run(0, private)
	check(1)
	setImage(good)
	check(0)
	must(os.WriteFile(pin, append(lock, ' '), 0600))
	run(1, private)
	must(os.WriteFile(pin, lock, 0600))
	must(os.WriteFile(private, append(component, 'x'), 0600))
	run(0, private)
	check(1)
	must(os.WriteFile(private, []byte("\x00asm\x01\x00\x00\x00"), 0600))
	run(1, private)
	must(os.WriteFile(private, component, 0600))
	check(0)
	must(os.Rename(private, private+".saved"))
	must(os.WriteFile(private, component, 0600))
	check(1)
	must(os.Rename(private+".saved", private))
	check(0)
	must(os.Chmod(private, 0644))
	run(1, private)
	must(os.Chmod(private, 0600))
	must(os.Link(private, private+"2"))
	run(1, private)
	must(os.Remove(private + "2"))
	must(os.Symlink(private, private+"3"))
	run(1, private+"3")
	must(os.WriteFile(root+"/inside", component, 0600))
	run(1, root+"/inside")
	if _, e := os.Lstat(root + "/.local/demo-identities"); !os.IsNotExist(e) {
		t.Fatal("created state")
	}
	for _, leaf := range []string{"demo-identities", "instances"} {
		parent := root + "/.local/" + leaf
		must(os.MkdirAll(parent, 0700))
		must(os.Symlink("missing", parent+"/fresh"))
		run(1, private)
		must(os.Remove(parent + "/fresh"))
		must(os.Chmod(parent, 0755))
		run(1, private)
		must(os.Chmod(parent, 0700))
	}
	run(0, private)
	if read("calls") != calls || read(receipt) != proof || read(inventory) != original {
		t.Fatal("build replay or inventory mutation")
	}
	for _, name := range []string{".local/demo-identities/fresh", ".local/instances/fresh", "started", "unexpected-demo"} {
		if _, e := os.Lstat(root + "/" + name); !os.IsNotExist(e) {
			t.Fatal(name)
		}
	}
	must(os.Remove(root + "/simulator"))
}

func simulatorFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/simulator-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Rebuild the fixture installation with one changed selection. An unreviewed
// change must fail even without a token. A separately reviewed build must
// reject the original token even when every other input is unchanged.
func simulatorVariant(t *testing.T, bin, name string, reviewed bool) string {
	t.Helper()
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var overlay struct{ Replace map[string]string }
	if err := json.Unmarshal(read(filepath.Join(filepath.Dir(bin), "overlay.json")), &overlay); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs("../restart/demo_simulator.go")
	if err != nil {
		t.Fatal(err)
	}
	from, to := "1700000000000", "1700000000001"
	if name == "identities" {
		from, to = "100000000000009", "200000000000008"
	}
	source := strings.Replace(string(read(path)), from, to, 1)
	if reviewed {
		fixture := string(simulatorFixture(t, name))
		hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
		source = strings.Replace(source, hash(fixture), hash(strings.Replace(fixture, from, to, 1)), 1)
	}
	overlay.Replace[path] = write("variant.go", []byte(source))
	data, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "fleetiq-deploy")
	if b, err := exec.Command("go", "build", "-overlay", write("variant.json", data), "-o", out, "../../cmd/fleetiq-deploy").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	return out
}
