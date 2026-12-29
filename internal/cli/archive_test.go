package cli_test

import (
	"os"
	"strings"
	"testing"
)

func installedArchive(t *testing.T, root string, run func(int, string, ...string) string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := root + "/.local/instances/fresh/"
	put := func(path, value string) { must(os.WriteFile(path, []byte(value), 0600)) }
	read := func(path string) string { b, e := os.ReadFile(path); must(e); return string(b) }
	must(os.Mkdir(root+"/local/archive", 0700))
	recipe := root + "/local/archive/compose.yaml"
	put(recipe, read("../../local/archive/compose.yaml"))
	const action = "archive-prepare"
	const settings = `{"endpoint":"https://storage.example/","tenantId":"synthetic-private","bucket":"archive","region":"eu"}`
	put(dir+"archive.json", settings)
	run(1, action)
	for _, key := range []string{"archive-access-key", "archive-secret-key"} {
		put(dir+key, "synthetic-private")
		must(os.Chmod(dir+key, 0666))
		run(1, action)
		must(os.Chmod(dir+key, 0644))
	}
	for _, bad := range []string{"http://storage.example/", "https://user@storage.example", "https://storage.example/sub", "https://storage.example/?q"} {
		put(dir+"archive.json", strings.Replace(settings, "https://storage.example/", bad, 1))
		run(1, action)
	}
	put(dir+"archive.json", settings)
	preview := run(0, action)
	fields := strings.Fields(preview)
	token := fields[len(fields)-1]
	must(os.Chmod(dir, 0755))
	run(1, action, "--execute", token)
	must(os.Chmod(dir, 0700))
	put(dir+"archive.json", strings.Replace(settings, "archive", "another", 1))
	run(1, action, "--execute", token)
	put(dir+"archive.json", settings)
	for _, fault := range []string{"replaced", "foreign", "oidc", "changed", "overlay", "consumer", "unhealthy", "endpoint"} {
		put(root+"/"+fault, "")
		run(1, action, "--execute", token)
		must(os.Remove(root + "/" + fault))
	}
	if run(0, action) != preview {
		t.Fatal("preview not restored")
	}
	put(dir+"archive-access-key", "synthetic-private-rotated")
	run(1, action, "--execute", token)
	journal := dir + "archive-state.json"
	for _, file := range []string{journal, root + "/archive"} {
		if _, e := os.Lstat(file); !os.IsNotExist(e) {
			t.Fatal("premature dispatch")
		}
	}
	fields = strings.Fields(run(0, action))
	token = fields[len(fields)-1]
	put(root+"/lost", "")
	run(1, action, "--execute", token)
	run(1, action, "--execute", token)
	for _, other := range []string{"restart", "down", "up", "bootstrap", "analytics-up", "pipeline-up"} {
		run(1, other)
	}
	must(os.Chmod(dir, 0755))
	run(1, action, "--recover", token)
	must(os.Chmod(dir, 0700))
	for _, fault := range []string{"archive-mount", "archive-env", "archive-hash", "archive-start", "archive-peer", "replaced", "oidc", "unhealthy", "endpoint", "foreign", "consumer", "partial"} {
		put(root+"/"+fault, "")
		run(1, action, "--recover", token)
		must(os.Remove(root + "/" + fault))
	}
	run(0, action, "--recover", token)
	put(root+"/archive-swap", "")
	run(1, action, "--recover", token)
	must(os.Remove(root + "/archive-swap"))
	run(0, action, "--recover", token)
	if read(root+"/archive") != "u" || strings.Contains(read(journal), "synthetic-private") {
		t.Fatal("archive replay or disclosure")
	}
	for _, file := range []string{root + "/lost", root + "/archive", journal} {
		must(os.Remove(file))
	}
	// Reset the synthetic project between the lost and clean reply cases.
	run(0, action, "--execute", token)
	run(0, action, "--recover", token)
	must(os.Remove(root + "/archive"))
	must(os.Remove(journal))
}
