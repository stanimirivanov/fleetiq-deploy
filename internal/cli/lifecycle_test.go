package cli_test

import (
	"fmt"
	"os"
	"testing"
)

var orphanRecords = []string{
	"cycle-02-restart-state.json", "cycle-02-up-intent", "cycle-01-restart-state.json",
	"cycle-01-bootstrap-intent", "down-result", "cycle-00-up-result",
	"cycle-16-down-intent", "cycle-x", "cycle-01-unknown",
	"up-intent", "up-result", "up-applied.json", "down-intent", "bootstrap-intent", "bootstrap-result",
}

// Keep the legacy recipe and CA but set aside all Go startup evidence.
// Restore the synthetic engine and instance before testing the Go path.
func legacyRestart(t *testing.T, root string, run func(int, string, ...string) string, preview func() string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := root + "/.local/instances/fresh/"
	records := []string{"init-state.json", "up-intent", "up-result", "up-applied.json"}
	for _, name := range records {
		must(os.Rename(dir+name, root+"/"+name))
	}
	plan := preview()
	overfull(t, dir, func() { run(1, "restart"); run(1, "restart", "--execute", plan) })
	for _, name := range orphanRecords {
		must(os.WriteFile(dir+name, []byte("orphan"), 0600))
		run(1, "restart")
		run(1, "restart", "--execute", plan)
		for _, path := range []string{root + "/restarted", dir + "restart-state.json"} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatal(name, path)
			}
		}
		must(os.Remove(dir + name))
	}
	if preview() != plan {
		t.Fatal("legacy preview changed")
	}
	must(os.WriteFile(root+"/lost", nil, 0600))
	run(1, "restart", "--execute", plan)
	must(os.Remove(root + "/lost"))
	for _, name := range orphanRecords {
		must(os.WriteFile(dir+name, []byte("orphan"), 0600))
		run(1, "restart", "--recover", plan)
		must(os.Remove(dir + name))
	}
	run(0, "restart", "--recover", plan)
	run(0, "restart", "--execute", preview())
	if calls, err := os.ReadFile(root + "/restarted"); err != nil || string(calls) != "rr" {
		t.Fatal("legacy restart replay or missing dispatch")
	}
	must(os.Remove(root + "/restarted"))
	must(os.Remove(dir + "restart-state.json"))
	for _, name := range records {
		must(os.Rename(root+"/"+name, dir+name))
	}
}

// Exceed the directory budget without relying on any reserved filename.
func overfull(t *testing.T, dir string, check func()) {
	t.Helper()
	var paths []string
	for i := range 128 {
		path := fmt.Sprintf("%s/extra-%d", dir, i)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	check()
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
