package verification_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

// These reviewed sources are inert inputs. Pin the entire renderer including
// expression escapes and the entire candidate including job-level overrides.
// Revisit all three together at maintainer cutover. Never auto-regenerate.
func TestProtectedWorkflow(t *testing.T) {
	for path, want := range map[string]string{
		".github/workflows/ci.yml":                 "10312322d6acc8319051bdc4214215d591a8f20342fd157c573986c0dd03b943",
		"tools/ci.mjs":                             "613dc83aab9acd59c177e4fd68e529bc02e280780ccfd81bd81914d670cfe67e",
		".github/workflows/manifest-candidate.yml": "b17182fa391b3de12a4346b92284f961b612dd186a3391faf3b801a80bff356f",
	} {
		raw, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
		if fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) != want {
			t.Errorf("%s changed; review caller parity, permissions and event safety", path)
		}
	}
}
