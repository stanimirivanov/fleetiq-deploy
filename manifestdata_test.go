package manifestdata

import (
	"bytes"
	"io/fs"
	"os"
	"testing"
)

// Fail the build checks when a new chart input is absent from both bundles.
// Read bytes only for explicitly embedded, regular chart files.
func TestChartCoverage(t *testing.T) {
	for _, chart := range []string{"charts/fleetiq-runtime", "charts/fleetiq-data", "charts/fleetiq-minimal-demo-operations"} {
		err := fs.WalkDir(os.DirFS("."), chart, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || path == chart+"/README.md" {
				return nil
			}
			b, e := Reviewed().ReadFile(path)
			if e != nil {
				b, e = Projection().ReadFile(path)
			}
			if e != nil || !d.Type().IsRegular() {
				t.Errorf("unregistered chart file %s", path)
				return nil
			}
			raw, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(b, raw) {
				t.Errorf("different chart bytes %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
