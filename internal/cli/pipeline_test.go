package cli_test

import (
	"os"
	"strings"
	"testing"
)

func installedPipeline(t *testing.T, root, httpsPort string, run func(int, string, ...string) string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := root + "/.local/instances/fresh/"
	must(os.MkdirAll(root+"/local/pipeline", 0700))
	overlay, e := os.ReadFile("../../local/pipeline/compose.yaml")
	must(e)
	put := func(path, value string) { must(os.WriteFile(path, []byte(value), 0600)) }
	read := func(path string) string { b, e := os.ReadFile(path); must(e); return string(b) }
	put(root+"/local/pipeline/compose.yaml", string(overlay))
	run(1, "pipeline-up")
	const config = `{"identityPolicy":"registered-identifiers","port":55027,"tenantId":"synthetic-private","channelId":"tcp","packageId":"vendor.a","packageVersion":"1"}`
	file := dir + "pipeline.json"
	for _, bad := range []string{httpsPort, "1023", "65536"} {
		put(file, strings.Replace(config, "55027", bad, 1))
		run(1, "pipeline-up")
	}
	put(file, config)
	put(dir+"alertmanager.yml", "synthetic")
	must(os.Chmod(dir+"alertmanager.yml", 0644))
	run(0, "restart")
	run(1, "pipeline-stop")
	token := func(action string) string { f := strings.Fields(run(0, action)); return f[len(f)-1] }
	up := token("pipeline-up")
	alternate := "15027"
	if alternate == httpsPort {
		alternate = "15028"
	}
	put(file, strings.Replace(config, "55027", alternate, 1))
	if token("pipeline-up") == up {
		t.Fatal("port not bound to preview")
	}
	run(1, "pipeline-up", "--execute", up)
	put(file, strings.Replace(config, "vendor.a", "vendor.b", 1))
	run(1, "pipeline-up", "--execute", up)
	put(file, config)
	put(root+"/lost", "")
	run(1, "pipeline-up", "--execute", up)
	run(1, "pipeline-up", "--execute", up)
	run(1, "pipeline-stop")
	for _, fault := range []string{"pipeline-pre-base", "public", "publish-all", "saved-port", "extra-port", "published", "channel", "endpoint", "partial-device", "replaced", "foreign", "consumer", "unhealthy"} {
		put(root+"/"+fault, "")
		run(1, "pipeline-up", "--recover", up)
		must(os.Remove(root + "/" + fault))
	}
	run(0, "pipeline-up", "--recover", up)
	run(0, "pipeline-up", "--recover", up)
	for _, fault := range []string{"device-swap", "bridge-swap"} {
		put(root+"/"+fault, "")
		run(1, "pipeline-up")
		run(1, "pipeline-stop")
		must(os.Remove(root + "/" + fault))
	}
	run(0, "pipeline-up", "--execute", token("pipeline-up"))
	stop := token("pipeline-stop")
	put(file, "broken")
	run(1, "pipeline-up")
	run(1, "pipeline-stop", "--execute", stop)
	run(1, "pipeline-stop", "--execute", stop)
	put(root+"/public", "")
	run(1, "pipeline-stop", "--recover", stop)
	must(os.Remove(root + "/public"))
	run(0, "pipeline-stop", "--recover", stop)
	must(os.Remove(root + "/lost"))
	put(file, config)
	for _, action := range []string{"restart", "down", "bootstrap", "up", "analytics-up"} {
		run(1, action)
	}
	for _, fault := range []string{"device-swap", "bridge-swap"} {
		put(root+"/"+fault, "")
		run(1, "pipeline-up")
		run(1, "pipeline-stop")
		must(os.Remove(root + "/" + fault))
	}
	run(0, "pipeline-up", "--execute", token("pipeline-up"))
	run(0, "pipeline-stop", "--execute", token("pipeline-stop"))
	if read(root+"/pipeline") != "usus" || read(root+"/started") != "upupup" || strings.Contains(read(dir+"pipeline-state.json"), "synthetic-private") {
		t.Fatal("unexpected pipeline effects")
	}
	must(os.Mkdir(root+"/local/analytics", 0700))
	put(root+"/local/analytics/compose.yaml", read("../../local/analytics/compose.yaml"))
	const both = "pipeline-analytics-up"
	approval := token(both)
	journal := dir + "pipeline-state.json"
	old := read(journal)
	put(file, strings.Replace(config, "vendor.a", "vendor.b", 1))
	run(1, both, "--execute", approval)
	put(file, config)
	for _, fault := range []string{"public", "saved-port", "bridge-swap", "partial-device", "router-collision"} {
		put(root+"/"+fault, "")
		run(1, both)
		run(1, both, "--execute", approval)
		must(os.Remove(root + "/" + fault))
	}
	if read(journal) != old || read(root+"/pipeline") != "usus" {
		t.Fatal("failed refusal")
	}
	put(root+"/lost", "")
	recoverAction := func(action, approval string, faults ...string) {
		run(1, action, "--execute", approval)
		run(1, action, "--execute", approval)
		run(1, "analytics-stop")
		for _, fault := range faults {
			put(root+"/"+fault, "")
			run(1, action, "--recover", approval)
			must(os.Remove(root + "/" + fault))
		}
		run(0, action, "--recover", approval)
		run(0, action, "--recover", approval)
	}
	recoverAction(both, approval, "analytics-pre-base", "partial-device", "partial-workers", "public", "extra-port", "router-unhealthy", "pipeline-exited", "analytics-exited")
	for _, action := range []string{"pipeline-up", "analytics-up", "restart", "down"} {
		run(1, action)
	}
	stop = token("analytics-stop")
	old = read(journal)
	for _, fault := range []string{"pipeline-restart", "pipeline-exited", "bridge-swap", "published", "public"} {
		put(root+"/"+fault, "")
		run(1, "analytics-stop", "--execute", stop)
		must(os.Remove(root + "/" + fault))
		if read(journal) != old || read(root+"/analytics") != "u" {
			t.Fatal("peer drift dispatched stop")
		}
	}
	put(file, "broken")
	recoverAction("analytics-stop", stop, "pipeline-restart", "pipeline-exited", "bridge-swap", "device-swap", "extra-port")
	put(file, config)
	must(os.Remove(root + "/lost"))
	run(0, both, "--execute", token(both))
	put(root+"/lost", "")
	recoverAction("pipeline-stop", token("pipeline-stop"), "analytics-restart", "analytics-exited", "receiver-swap", "worker-swap", "partial-workers")
	recoverAction("analytics-stop", token("analytics-stop"), "pipeline-restart", "bridge-swap", "public")
	must(os.Remove(root + "/lost"))
	if read(root+"/pipeline") != "ususus" || read(root+"/analytics") != "usus" || read(root+"/combined") != "uu" || read(root+"/started") != "upupup" {
		t.Fatal("unexpected combined effects")
	}
	must(os.Remove(root + "/analytics"))
	// Reset only the synthetic overlay before the independent analytics scenario.
	must(os.Remove(root + "/pipeline"))
	must(os.Remove(dir + "pipeline-state.json"))
	put(root+"/lost", "")
	recoverAction(both, token(both), "pipeline-pre-base", "analytics-pre-base")
	must(os.Remove(root + "/lost"))
	run(0, both, "--execute", token(both))
	if read(root+"/combined") != "uuu" {
		t.Fatal("fresh combined replay")
	}
	must(os.Remove(root + "/analytics"))
	must(os.Remove(root + "/pipeline"))
	must(os.Remove(journal))
	must(os.Remove(dir + "alertmanager.yml"))
}
