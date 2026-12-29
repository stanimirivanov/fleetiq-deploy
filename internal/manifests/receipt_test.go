package manifests

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestPhaseFingerprintPreservesSourceOrder(t *testing.T) {
	raw := []byte("---\nz: 2\na: [true, false]\n---\nx: '<&>'\n")
	want := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(`[{"z":2,"a":[true,false]},{"x":"<&>"}]`)))
	if got, err := phaseFingerprint(raw, 2); err != nil || got != want {
		t.Fatalf("ordered digest %s %v", got, err)
	}
	if _, err := phaseFingerprint(raw, 1); err == nil {
		t.Fatal("unmeasured document accepted")
	}
}

func TestRecoveryPodCannotAddAuthority(t *testing.T) {
	base := Document{"spec": Document{"containers": []any{Document{"name": "reader"}}}}
	if err := recoveryPolicy(base, Document{"spec": Document{"hostNetwork": true}}, "tenant-recovery-normal", "image"); err == nil {
		t.Fatal("changed recovery pod accepted")
	}
}
