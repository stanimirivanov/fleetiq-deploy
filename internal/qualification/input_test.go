package qualification_test

import (
	"encoding/json/v2"
	"os"
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/qualification"
)

func TestReviewedBundle(t *testing.T) {
	raw, err := os.ReadFile("../verification/testdata/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	b, id, err := qualification.Bundle(strings.Repeat("a", 40), raw)
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Files map[string]string `json:"files"`
	}
	if json.Unmarshal(b, &input) != nil || len(input.Files) != 28 {
		t.Fatal("missing files")
	}
	if _, err := qualification.Check(b, id); err != nil {
		t.Fatal(err)
	}
	if _, err := qualification.Check(append(b, ' '), id); err == nil {
		t.Fatal("substitution")
	}
	if _, _, err := qualification.Bundle(strings.Repeat("a", 40), []byte("{}")); err == nil {
		t.Fatal("empty receipt")
	}
}
