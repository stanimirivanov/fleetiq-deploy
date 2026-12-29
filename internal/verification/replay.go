package verification

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Source captures rev-parse HEAD, ls-files --stage -z, ls-files --cached
// --others --exclude-standard -z and the exact bytes for each listed path.
type Source struct {
	Head, Index, Paths string
	Files              map[string][]byte
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (s Source) Fingerprint() string {
	paths, ok := strings.CutSuffix(s.Paths, "\x00")
	if !ok || !revision.MatchString(s.Head) || !strings.HasSuffix(s.Index, "\x00") || !utf8.ValidString(s.Index) {
		return ""
	}
	names := strings.Split(paths, "\x00")
	if len(names) != len(s.Files) {
		return ""
	}
	// Match the UTF-16 sort order used by the frozen verifier.
	slices.SortFunc(names, func(a, b string) int { return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) })
	h := sha256.New()
	fmt.Fprint(h, s.Head, s.Index)
	for i, name := range names {
		b, exists := s.Files[name]
		if !exists || !fs.ValidPath(name) || name == "." || i > 0 && name == names[i-1] {
			return ""
		}
		if i > 0 {
			h.Write([]byte("\n"))
		}
		fmt.Fprintf(h, "%s\x00%s", name, digest(b))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Response is an offline recording. Only manifests carries stdout. Both OCI
// sensors report the digest of the consumed JSON payload without its final LF.
type Response struct {
	Name, Status, Output, Qualification string
}

type Check struct{ Name, Outcome string }

// Report deliberately has no CI serialization or publication adapter.
type Report struct {
	SchemaVersion                                   int
	Group, Head, SourceBefore, SourceAfter, Outcome string
	Checks                                          []Check
	Consumed                                        int
}

// Frozen reconstruction of JSON.stringify(checkManifests()) in declaration
// order. Never feed the installed CLI's sorted JSON directly to an OCI caller.
//
//go:embed testdata/qualification.json
var orderedQualification []byte

const installedReceipt = "2b1adf3b39ba081ac9882e219f9b3fe6466f3013b75698fbf1daae8078e5adc7"

// Replay follows verify.mjs in memory. It never submits jobs or imports
// artifacts. Failures retain only the attempted prefix and no child output.
func Replay(group, head string, sources []Source, replies []Response) Report {
	r := Report{SchemaVersion: 1, Group: group, Head: head, Outcome: "incomplete"}
	names, ok := Groups()[group]
	if !ok || len(sources) == 0 || sources[0].Head != head {
		return r
	}
	r.SourceBefore = sources[0].Fingerprint()
	if r.SourceBefore == "" {
		return r
	}
	sources = sources[1:]
	var qualification string
	consume := func(name string) bool {
		if r.Consumed >= len(replies) {
			return false
		}
		c := replies[r.Consumed]
		r.Consumed++
		if c.Name != name || c.Status != "passed" {
			return false
		}
		switch name {
		case "manifests":
			q, ok := Qualification([]byte(c.Output))
			if !ok {
				return false
			}
			qualification = digest(q)
		case "oci-packages", "oci-packages-kubernetes":
			return qualification != "" && c.Qualification == qualification
		}
		return true
	}
	for _, name := range names {
		r.Checks = append(r.Checks, Check{name, "failed"})
		switch name {
		case "oci-packages":
			// qualifyPackages runs its own fresh gate, even under acceptance.
			if !consume("manifests") {
				return r
			}
		case "oci-packages-kubernetes":
			if len(sources) < 2 || sources[0].Fingerprint() != r.SourceBefore {
				return r
			}
			sources = sources[1:]
		}
		if !consume(name) {
			return r
		}
		r.Checks[len(r.Checks)-1].Outcome = "passed"
	}
	if len(sources) != 1 || r.Consumed != len(replies) {
		return r
	}
	r.SourceAfter = sources[0].Fingerprint()
	if r.SourceAfter == r.SourceBefore {
		r.Outcome = "passed"
	}
	return r
}

// Qualification returns the original package wire order only for the complete
// installed manifest receipt. No caller-supplied ordering enters the BOM.
func Qualification(raw []byte) ([]byte, bool) {
	var installed, ordered any
	if digest(raw) != installedReceipt || json.Unmarshal(raw, &installed) != nil || json.Unmarshal(orderedQualification, &ordered) != nil || !reflect.DeepEqual(installed, ordered) {
		return nil, false
	}
	return slices.Clone(orderedQualification), true
}

// MatchesQualification checks the exact ordered OCI input, including member order.
func MatchesQualification(raw []byte) bool { return string(raw) == string(orderedQualification) }
