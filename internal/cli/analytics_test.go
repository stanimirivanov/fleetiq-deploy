package cli_test

import (
	"os"
	"strings"
	"testing"
)

func installedAnalytics(t *testing.T, root string, run func(int, string, ...string) string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := root + "/.local/instances/fresh/"
	overlay, e := os.ReadFile("../../local/analytics/compose.yaml")
	must(e)
	must(os.WriteFile(root+"/local/analytics/compose.yaml", overlay, 0600))
	run(1, "analytics-up")
	must(os.WriteFile(dir+"alertmanager.yml", []byte("synthetic-private"), 0644))
	must(os.Chmod(dir+"alertmanager.yml", 0644))
	run(0, "restart")
	run(1, "analytics-stop")
	if !strings.Contains(run(0, "analytics-up"), "notification-worker") {
		t.Fatal("missing scope")
	}
	token := func(action string) string { f := strings.Fields(run(0, action)); return f[len(f)-1] }
	put := func(path, value string) { must(os.WriteFile(path, []byte(value), 0600)) }
	read := func(path string) string { b, e := os.ReadFile(path); must(e); return string(b) }
	up := token("analytics-up")
	put(root+"/router-collision", "")
	run(1, "analytics-up", "--execute", up)
	must(os.Remove(root + "/router-collision"))
	run(1, "analytics-up", "--recover", up)
	must(os.Chmod(dir+"alertmanager.yml", 0666))
	run(1, "analytics-up", "--execute", up)
	must(os.Chmod(dir+"alertmanager.yml", 0644))
	run(1, "analytics-up", "--execute", up)
	up = token("analytics-up")
	put(root+"/lost", "")
	run(1, "analytics-up", "--execute", up)
	run(1, "analytics-up", "--execute", up)
	run(1, "analytics-stop")
	run(1, "analytics-up", "--recover", strings.Repeat("e", 64))
	for _, fault := range []string{"analytics-pre-base", "foreign", "consumer", "endpoint", "partial-workers", "wrong-worker", "router-unhealthy", "worker-mount", "overlay", "replaced", "unhealthy"} {
		put(root+"/"+fault, "")
		run(1, "analytics-up", "--recover", up)
		must(os.Remove(root + "/" + fault))
	}
	run(0, "analytics-up", "--recover", up)
	run(0, "analytics-up", "--recover", up)
	run(0, "analytics-up", "--execute", token("analytics-up"))
	stop := token("analytics-stop")
	config := read(dir + "config.json")
	put(dir+"config.json", "broken")
	run(1, "analytics-up")
	run(1, "analytics-stop", "--execute", stop)
	run(1, "analytics-stop", "--execute", stop)
	run(0, "analytics-stop", "--recover", stop)
	run(0, "analytics-stop", "--execute", token("analytics-stop"))
	for _, action := range []string{"restart", "down", "bootstrap", "up"} {
		run(1, action)
	}
	if read(root+"/analytics") != "us" || read(root+"/started") != "upupup" || strings.Contains(read(dir+"analytics-state.json"), "synthetic-private") {
		t.Fatal("unexpected dispatch or private data")
	}
	put(dir+"config.json", config)
	must(os.Remove(root + "/lost"))
	run(1, "analytics-up", "--execute", up)
	put(root+"/wrong-worker", "")
	run(1, "analytics-up")
	must(os.Remove(root + "/wrong-worker"))
	resume := token("analytics-up")
	for _, fault := range []string{"saved-port", "publish-all"} {
		put(root+"/"+fault, "")
		run(1, "analytics-up")
		run(1, "analytics-up", "--execute", resume)
		if read(root+"/analytics") != "us" {
			t.Fatal("unsafe resume dispatched")
		}
		must(os.Remove(root + "/" + fault))
	}
	run(0, "analytics-up", "--execute", resume)
	const both = "pipeline-analytics-up"
	oldJournal := read(dir + "analytics-state.json")
	expand := token(both)
	put(root+"/pipeline-pre-base", "")
	run(1, both, "--execute", expand)
	must(os.Remove(root + "/pipeline-pre-base"))
	run(0, both, "--recover", expand)
	run(0, "pipeline-stop", "--execute", token("pipeline-stop"))
	if read(root+"/analytics") != "usu" || read(root+"/pipeline") != "us" || read(dir+"analytics-state.json") == oldJournal {
		t.Fatal("analytics transition")
	}
	// Restore the independent synthetic standalone case.
	must(os.Remove(root + "/pipeline"))
	put(dir+"analytics-state.json", oldJournal)
	must(os.Rename(dir+"alertmanager.yml", root+"/saved-router"))
	run(0, "analytics-stop", "--execute", token("analytics-stop"))
	if read(root+"/analytics") != "usus" {
		t.Fatal("wrong restart scope")
	}
	must(os.Rename(root+"/saved-router", dir+"alertmanager.yml"))
	run(1, "analytics-up")
}
