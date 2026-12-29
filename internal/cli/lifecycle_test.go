package cli_test

import (
	"fmt"
	"os"
	"testing"
)

const instanceLimit = 126

var orphanRecords = []string{
	"analytics-state.json",
	"archive-state.json",
	"pipeline-state.json",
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
	// Reserve the last of 126 entries for the journal before dispatch.
	clearPadding := padInstance(t, dir, instanceLimit-1)
	must(os.WriteFile(dir+"last", nil, 0600))
	run(1, "restart")
	run(1, "restart", "--execute", plan)
	must(os.Remove(dir + "last"))
	if preview() != plan {
		t.Fatal("legacy preview changed")
	}
	must(os.WriteFile(root+"/lost", nil, 0600))
	run(1, "restart", "--execute", plan)
	must(os.Remove(root + "/lost"))
	clearPadding()
	for _, name := range orphanRecords {
		must(os.WriteFile(dir+name, []byte("orphan"), 0600))
		run(1, "restart", "--recover", plan)
		must(os.Remove(dir + name))
	}
	clearPadding = padInstance(t, dir, instanceLimit)
	run(0, "restart", "--recover", plan)
	run(0, "restart", "--execute", preview())
	if calls, err := os.ReadFile(root + "/restarted"); err != nil || string(calls) != "rr" {
		t.Fatal("legacy restart replay or missing dispatch")
	}
	clearPadding()
	must(os.Remove(root + "/restarted"))
	must(os.Remove(dir + "restart-state.json"))
	for _, name := range records {
		must(os.Rename(root+"/"+name, dir+name))
	}
}

func padInstance(t *testing.T, dir string, total int) func() {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i := len(entries); i < total; i++ {
		path := fmt.Sprintf("%s/extra-%d", dir, i)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return func() {
		for _, path := range paths {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
	}
}
