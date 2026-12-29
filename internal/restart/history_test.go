package restart

import (
	"os"
	"testing"

	"github.com/stanimirivanov/deployment-primitives/lock"
)

// Exercise the directory limit with every optional record, including the
// router and pipeline selections without an applied overlay. No history is compacted.
func TestLastDownWithBothSelections(t *testing.T) {
	s := fixture(t)
	h, e := lock.Acquire(t.Context(), lock.Scope{Directory: s.dir})
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	u := startup{builder: builder{site: s}, instanceLock: h}
	u.archived = map[string]bool{}
	u.cycle = maxCycles - 1
	for _, name := range []string{initReceipt, bootstrapInput, bootstrapIntent, bootstrapResult, routerFile, "pipeline.json", archiveFile, accessFile, secretFile} {
		write(t, s.dir+"/"+name, []byte("fixture"))
	}
	u.archived[bootstrapIntent], u.archived[bootstrapResult] = true, true
	for i := 0; i < maxCycles; i++ {
		for _, key := range []string{upIntent, recipe, upResult, appliedState, journal, downIntent, downResult} {
			name := cycleFile(i, key)
			if i == u.cycle && key == downResult {
				continue
			}
			write(t, s.dir+"/"+name, []byte("fixture"))
			if i < u.cycle {
				u.archived[name] = true
			}
		}
	}
	check := func() bool {
		return u.state(startupPlan{Token: "fixture", Recipe: []byte("fixture")}, true, u.file(journal), u.file(downIntent), u.file(downResult)) && u.finishDown()
	}
	if !check() {
		t.Fatal("initial finalization refused")
	}
	if !check() {
		t.Fatal("repeat recovery blocked after finalization")
	}
	write(t, s.dir+"/overflow", []byte("fixture"))
	if check() {
		t.Fatal("accepted overflow")
	}
	for _, name := range []string{"overflow", u.file(downIntent), u.file(downResult)} {
		if e := os.Remove(s.dir + "/" + name); e != nil {
			t.Fatal(e)
		}
	}
	u.overlayScope = &overlayInspection{group: combinedGroup}
	write(t, s.dir+"/"+pipelineJournal, []byte("fixture"))
	if !u.state(startupPlan{Token: "fixture", Recipe: []byte("fixture")}, true, u.file(journal)) {
		t.Fatal("combined journal refused in final cycle")
	}
	if err := os.Remove(s.dir + "/" + pipelineJournal); err != nil {
		t.Fatal(err)
	}
	u.overlayScope = &overlayInspection{group: archiveGroup}
	if u.saveArchive(archiveRecord{Worker: &workerRecord{}}) != nil || !u.state(startupPlan{Token: "fixture", Recipe: []byte("fixture")}, true, u.file(journal)) {
		t.Fatal("worker journal refused in final cycle")
	}
}
