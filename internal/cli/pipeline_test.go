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
	must(os.Mkdir(root+"/local/pipeline", 0700))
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
	for _, fault := range []string{"public", "publish-all", "saved-port", "extra-port", "published", "channel", "endpoint", "partial-device", "replaced", "foreign", "consumer", "unhealthy"} {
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
	// Reset only the synthetic overlay before the independent analytics scenario.
	must(os.Remove(root + "/pipeline"))
	must(os.Remove(dir + "pipeline-state.json"))
	must(os.Remove(dir + "alertmanager.yml"))
}
