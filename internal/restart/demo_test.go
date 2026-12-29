package restart

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDemoComponentBoundary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "component")
	header := []byte("\x00asm\x0d\x00\x01\x00")
	if err := os.WriteFile(path, header, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		size  int64
		admit bool
	}{{7, false}, {8, true}, {8 << 20, true}, {8<<20 + 1, false}, {8, true}} {
		if err := os.Truncate(path, tc.size); err != nil {
			t.Fatal(err)
		}
		if _, err := demoComponent(root, path); (err == nil) != tc.admit {
			t.Fatalf("size %d: %v", tc.size, err)
		}
	}
}
