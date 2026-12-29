package release

import (
	"bytes"
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"math/big"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stanimirivanov/deployment-primitives/archive"
	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/internal/verification"
	"go.yaml.in/yaml/v3"
)

// Normalized GitHub observations are trusted only under the external review pin.
type run struct {
	Repository, Revision, Builder, Event, Branch, Status, Conclusion    string
	Actor, Trigger, Merger, MergeRevision, ArtifactName, ArtifactDigest string
	ID, Attempt, ArtifactCount                                          int64
	Maintainers                                                         map[string]string
	Expires                                                             time.Time
}

var actor = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}$")

func (v run) matches(role string, s selection, until time.Time) bool {
	repo := "stanimirivanov/fleetiq-" + map[string]string{"ux": "ui", "backend": "platform", "package": "deploy"}[role]
	builder := ".github/workflows/publish-image.yml"
	if role == "package" {
		builder = ".github/workflows/publish-release.yml"
	}
	prefix := map[string]string{"ux": "ux-image-reports", "backend": "backend-publication", "package": "release-package-reports"}[role]
	p := s.Publication
	for _, a := range []string{v.Actor, v.Trigger, v.Merger} {
		if !actor.MatchString(a) || (v.Maintainers[a] != "maintain" && v.Maintainers[a] != "admin") {
			return false
		}
	}
	return s.Source.Repository == repo &&
		v.Repository == repo &&
		v.Revision == s.Source.Revision &&
		v.MergeRevision == v.Revision &&
		v.Builder == builder &&
		v.Event == "workflow_dispatch" &&
		v.Branch == "main" &&
		v.Status == "completed" &&
		v.Conclusion == "success" &&
		v.ID == p.Run &&
		v.Attempt == p.Attempt &&
		v.ArtifactCount == 1 &&
		v.ArtifactName == fmt.Sprintf("%s-%d-%d", prefix, v.ID, v.Attempt) &&
		v.ArtifactDigest == p.Artifact &&
		!v.Expires.Before(until)
}

func identity(raw jsontext.Value, id int64) bool {
	if id < 1 || id > 1<<53-1 {
		return false
	}
	n := strconv.FormatInt(id, 10)
	return string(raw) == n || string(raw) == strconv.Quote(n)
}

type publication struct {
	Format        string `json:"format"`
	Outcome       string `json:"outcome"`
	Image         string `json:"image"`
	Archive       string `json:"archive"`
	BOM           string `json:"bom"`
	Qualification string `json:"qualification"`
	Inventory     struct {
		Digest string `json:"digest"`
		Count  int    `json:"count"`
	} `json:"inventory"`
	Source struct {
		Revision string `json:"revision"`
		Dirty    *bool  `json:"dirty"`
	} `json:"source"`
	Authorization struct {
		Repository string         `json:"repository"`
		Revision   string         `json:"revision"`
		Actor      string         `json:"actor"`
		Trigger    string         `json:"triggeringActor"`
		Run        jsontext.Value `json:"run"`
		Attempt    jsontext.Value `json:"attempt"`
	} `json:"authorization"`
}

func (b bundle) publication(role string, s selection, r review, migrations []any) bool {
	v := r.Runs[role]
	if !v.matches(role, s, r.ValidUntil) {
		return false
	}
	z := b.read(role+".zip", 128<<20)
	if digest(z) != v.ArtifactDigest {
		return false
	}
	reports := map[string][]byte{}
	limits := archive.Limits{Format: archive.ZIP, Compressed: 128 << 20, Expanded: 256 << 20, Entry: 32<<20 - 1, Members: 128}
	err := archive.Walk(b.ctx, bytes.NewReader(z), limits, func(name string, raw []byte) error {
		if !strings.HasSuffix(name, ".json") {
			return refused
		}
		if role == "ux" {
			dir := fmt.Sprintf("%d-%d/", v.ID, v.Attempt)
			if !strings.HasPrefix(name, dir) {
				return nil
			}
			name = strings.TrimPrefix(name, dir)
		}
		if path.Base(name) != name {
			return refused
		}
		reports[name] = raw
		return nil
	})
	raw := reports["publication.json"]
	var rec publication
	if err != nil || digest(raw) != s.Publication.Record || json.Unmarshal(raw, &rec) != nil {
		return false
	}
	a := rec.Authorization
	if a.Repository != v.Repository ||
		a.Revision != v.Revision ||
		a.Actor != v.Actor ||
		a.Trigger != v.Trigger ||
		!identity(a.Run, v.ID) ||
		!identity(a.Attempt, v.Attempt) ||
		rec.Source.Dirty == nil ||
		*rec.Source.Dirty ||
		rec.Source.Revision != v.Revision ||
		rec.Image != s.Reference ||
		rec.Outcome != "published" {
		return false
	}
	q := reports["qualification.json"]
	if digest(q) != rec.Qualification {
		return false
	}
	if role == "package" {
		return verification.PackageReceipt(q, v.Revision, r.Observed) &&
			b.checkPackage(s, rec, reports["package-bom.json"], q, r)
	}
	var result struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(q, &result) != nil || result.Outcome != "passed" {
		return false
	}
	if rec.Format != "fleetiq-image-publication.v1" || !b.imageGraph(s.Reference, v.Repository, s.Source) {
		return false
	}
	if role == "ux" {
		return true
	}
	inventory := reports["migrations.json"]
	var inv struct {
		Format     string `json:"format"`
		Algorithm  string `json:"checksum_algorithm"`
		Migrations []any  `json:"migrations"`
	}
	if digest(inventory) != rec.Inventory.Digest ||
		json.Unmarshal(inventory, &inv) != nil ||
		inv.Format != "fleetiq-migrations.v1" ||
		inv.Algorithm != "sha384" ||
		len(migrations) != rec.Inventory.Count ||
		!reflect.DeepEqual(inv.Migrations, migrations) {
		return false
	}
	prev := big.NewInt(-1)
	for _, m := range migrations {
		version, ok := new(big.Int).SetString(m.(map[string]any)["version"].(string), 10)
		if !ok || version.Cmp(prev) <= 0 {
			return false
		}
		prev = version
	}
	return true
}

type chart struct {
	Reference string `json:"reference"`
	Archive   string `json:"archive"`
}
type bom struct {
	Format        string           `json:"format"`
	Source        source           `json:"source"`
	Version       string           `json:"version"`
	Toolchain     string           `json:"toolchain"`
	Qualification string           `json:"qualification"`
	Charts        map[string]chart `json:"charts"`
}

func (b bundle) checkPackage(s selection, rec publication, raw, q []byte, r review) bool {
	var inv bom
	var compact bytes.Buffer
	lock, e := data.Release().ReadFile("tools/manifests/tools.lock.json")
	if e != nil ||
		rec.Format != "fleetiq-package-publication.v1" ||
		!hashPattern.MatchString(rec.Archive) ||
		digest(raw) != rec.BOM ||
		!contract("package-bom", raw, &inv) ||
		inv.Source != s.Source ||
		inv.Version != fmt.Sprintf("0.1.0-r%s.run%d.attempt%d", s.Source.Revision, s.Publication.Run, s.Publication.Attempt) ||
		inv.Toolchain != digest(lock) ||
		stdjson.Compact(&compact, q) != nil ||
		inv.Qualification != digest(compact.Bytes()) {
		return false
	}
	var types map[string]string
	if len(r.HelmTypes) != 0 && (json.Unmarshal(r.HelmTypes, &types) != nil || len(types) != 1+len(inv.Charts)) {
		return false
	}
	if !b.helmGraph(s.Reference, s.Source.Repository+"/fleetiq-release", rec.Archive, types) {
		return false
	}
	for role, c := range inv.Charts {
		if !b.helmGraph(c.Reference, s.Source.Repository+"/fleetiq-"+role, c.Archive, types) {
			return false
		}
	}
	files := map[string][]byte{}
	limits := archive.Limits{Format: archive.TarGzip, Compressed: 4 << 20, Expanded: 8 << 20, Entry: 2 << 20, Members: 3}
	err := archive.Walk(b.ctx, bytes.NewReader(b.blob(rec.Archive, 4<<20)), limits, func(name string, v []byte) error { files[name] = v; return nil })
	var meta struct {
		API                              string `yaml:"apiVersion"`
		Name, Version, Type, Description string
	}
	decoder := yaml.NewDecoder(bytes.NewReader(files["fleetiq-release/Chart.yaml"]))
	decoder.KnownFields(true)
	return err == nil &&
		decoder.Decode(&meta) == nil &&
		decoder.Decode(new(any)) == io.EOF &&
		meta.API == "v2" &&
		meta.Name == "fleetiq-release" &&
		meta.Type == "application" &&
		meta.Version == inv.Version &&
		string(bytes.TrimSpace(files["fleetiq-release/values.yaml"])) == "{}" &&
		bytes.Equal(files["fleetiq-release/release.json"], raw)
}

// ValidatePackageBOM applies the release contract before packaging a
// disposable loopback envelope. It confers no publication authority.
func ValidatePackageBOM(raw []byte) bool {
	return contract("package-bom", raw, new(bom))
}
