package manifests

import (
	"testing"
	"testing/fstest"
)

func TestBootstrapPhaseRejectsExtraSettings(t *testing.T) {
	phase := databasePhase{name: "bootstrap", bootstrap: true, maintenance: true}
	const want = "workloadDatabase:\n  workloads: []\n  maintenance: true\n  bootstrapLogin: true\n"
	for _, extra := range []string{"  migrationLogin: false\n", "---\n{}\n"} {
		file := &fstest.MapFile{Data: []byte(want + extra)}
		fixture := fstest.MapFS{demo + "/bootstrap.yaml": file}
		if phase.checkValues(fixture) == nil {
			t.Fatal("extra phase setting accepted")
		}
		file.Data = []byte(want)
		if err := phase.checkValues(fixture); err != nil {
			t.Fatal(err)
		}
	}
}
