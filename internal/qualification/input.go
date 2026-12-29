// Package qualification implements the disposable OCI pilot. It cannot issue
// a protected receipt or select a publication destination.
package qualification

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"strings"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/internal/verification"
)

const MaxBundle = 768 << 10
const lockPath = "tools/manifests/tools.lock.json"

var incomplete = errors.New("incomplete OCI qualification")
var revision = regexp.MustCompile("^[a-f0-9]{40}$")

func digest(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

type Input struct {
	Revision      string            `json:"revision"`
	Qualification jsontext.Value    `json:"qualification"`
	Files         map[string]string `json:"files"`
}

func packageFiles() (map[string]string, error) {
	files := map[string]string{}
	for _, tree := range []fs.FS{data.Reviewed(), data.Projection(), data.Release()} {
		err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			switch name {
			case lockPath, "environments/local-preview/runtime.yaml", "environments/local-preview/data.yaml", "environments/qualified-local-preview/runtime.yaml", "environments/qualified-local-preview/data.yaml":
			default:
				if !strings.HasPrefix(name, "charts/fleetiq-runtime/") && !strings.HasPrefix(name, "charts/fleetiq-data/") {
					return nil
				}
			}
			b, err := fs.ReadFile(tree, name)
			files[name] = string(b)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Bundle pairs the installed receipt with the exact source embedded at build.
// The reviewed build revision must come from the caller.
func Bundle(head string, receipt []byte) ([]byte, string, error) {
	q, ok := verification.Qualification(receipt)
	files, err := packageFiles()
	if !ok || err != nil || !revision.MatchString(head) {
		return nil, "", incomplete
	}
	b, err := json.Marshal(Input{head, q, files}, json.Deterministic(true))
	if err != nil || len(b) > MaxBundle {
		return nil, "", incomplete
	}
	return b, digest(b), nil
}

func Check(raw []byte, id string) (Input, error) {
	var in Input
	files, err := packageFiles()
	if err != nil || len(raw) > MaxBundle || digest(raw) != id || json.Unmarshal(raw, &in, json.RejectUnknownMembers(true)) != nil || !revision.MatchString(in.Revision) || !maps.Equal(in.Files, files) || !verification.MatchesQualification(in.Qualification) {
		return Input{}, incomplete
	}
	return in, nil
}

var hash = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
