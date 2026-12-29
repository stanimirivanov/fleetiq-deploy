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
	for _, key := range []string{"archive-access-key", "archive-secret-key"} {
		put(dir+key, "synthetic-private")
		must(os.Chmod(dir+key, 0644))
	}
	preview := run(0, action)
	fields := strings.Fields(preview)
	token := fields[len(fields)-1]
	put(root+"/lost", "")
	run(1, action, "--execute", token)
	run(1, action, "--execute", token)
	run(0, action, "--recover", token)
	run(0, action, "--recover", token)
	journal := dir + "archive-state.json"
	if read(root+"/archive") != "u" || strings.Contains(read(journal), "synthetic-private") {
		t.Fatal("archive replay or disclosure")
	}
	for _, file := range []string{root + "/lost", root + "/archive", journal} {
		must(os.Remove(file))
	}
}
