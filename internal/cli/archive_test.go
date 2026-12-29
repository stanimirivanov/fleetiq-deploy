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
	run(1, "archive-up")
	run(1, action, "--execute", token)
	run(1, action, "--execute", token)
	run(1, "archive-up")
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
	workerToken := func(action string) string { f := strings.Fields(run(0, action)); return f[len(f)-1] }
	run(1, "archive-stop")
	run(1, "archive-restart")
	const start, stop, restart = "archive-up", "archive-stop", "archive-restart"
	calls := root + "/archiver"
	up := workerToken(start)
	prepared := read(journal)
	for _, fault := range []string{"archive-swap", "archive-later", "archive-peer", "archive-mount", "replaced", "consumer", "oidc", "changed", "foreign", "endpoint"} {
		put(root+"/"+fault, "")
		run(1, start, "--execute", up)
		must(os.Remove(root + "/" + fault))
	}
	for _, key := range []string{"root-ca.crt", "bootstrap-result", "cycle-02-up-applied.json"} {
		contents := read(dir + key)
		put(dir+key, "invalid")
		run(1, start, "--execute", up)
		put(dir+key, contents)
	}
	if _, e := os.Lstat(calls); !os.IsNotExist(e) || read(journal) != prepared {
		t.Fatal("worker dispatched before restoration")
	}
	put(root+"/lost", "")
	run(1, start, "--execute", up)
	run(1, start, "--execute", up)
	run(1, action, "--recover", token)
	run(1, stop, "--recover", up)
	for _, fault := range []string{"preparation-stale", "archiver-old", "archive-intruder", "key-swap", "wrong-worker", "tenant-drift", "worker-mount", "publish-all", "archive-later"} {
		put(root+"/"+fault, "")
		run(1, start, "--recover", up)
		must(os.Remove(root + "/" + fault))
	}
	run(0, start, "--recover", up)
	run(0, start, "--recover", up)
	run(0, start, "--execute", workerToken(start))
	for _, other := range []string{"up", "down", "restart", "bootstrap", "analytics-up", "pipeline-up", "pipeline-analytics-up"} {
		run(1, other)
	}
	halt := workerToken(stop)
	current := read(journal)
	for _, fault := range []string{"archiver-swap", "archiver-restart", "egress-swap", "archive-swap", "archive-intruder", "key-swap", "saved-port", "tenant-drift"} {
		put(root+"/"+fault, "")
		run(1, stop, "--execute", halt)
		must(os.Remove(root + "/" + fault))
	}
	if read(calls) != "u" || read(journal) != current {
		t.Fatal("unexpected dispatch or intent")
	}
	run(1, stop, "--execute", halt)
	run(1, stop, "--execute", halt)
	run(0, stop, "--recover", halt)
	run(0, stop, "--execute", workerToken(stop))
	put(root+"/saved-port", "")
	run(1, restart)
	must(os.Remove(root + "/saved-port"))
	again := workerToken(restart)
	run(1, restart, "--execute", again)
	run(1, restart, "--execute", again)
	put(root+"/stale-start", "")
	run(1, restart, "--recover", again)
	must(os.Remove(root + "/stale-start"))
	run(0, restart, "--recover", again)
	must(os.Remove(root + "/lost"))
	run(0, restart, "--execute", workerToken(restart))
	run(0, stop, "--execute", workerToken(stop))
	run(0, start, "--execute", workerToken(start))
	last := workerToken(stop)
	put(dir+"archive-secret-key", "synthetic-private-rotated")
	run(1, stop, "--execute", last)
	if read(calls) != "usrrsu" || read(root+"/archive") != "u" || strings.Contains(read(journal), "synthetic-private") {
		t.Fatal("replay, backend change or disclosure")
	}
	must(os.Remove(calls))
	must(os.Remove(root + "/archive"))
	must(os.Remove(journal))
}
