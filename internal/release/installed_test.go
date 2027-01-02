package release_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/internal/verifytest"
)

type obj = map[string]any

func encode(v any) []byte { raw, e := json.Marshal(v, json.Deterministic(true)); must(e); return raw }
func must(e error) {
	if e != nil {
		panic(e)
	}
}
func sum(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

type fixture struct {
	dir                        string
	review, release, candidate obj
	layer                      string
	excess                     bool
	helmManifest               []byte
	helmTypes                  obj
}

func (f *fixture) write(name string, b []byte) string {
	must(os.WriteFile(filepath.Join(f.dir, name), b, 0600))
	return sum(b)
}
func (f *fixture) store(media string, raw []byte) obj {
	id := sum(raw)
	f.write(id[7:], raw)
	return obj{"mediaType": media, "size": len(raw), "digest": id}
}
func (f *fixture) manifest(config, layer obj) obj {
	const media = "application/vnd.oci.image.manifest.v1+json"
	return f.store(media, encode(obj{"schemaVersion": 2, "mediaType": media, "config": config, "layers": []obj{layer}}))
}
func (f *fixture) helm(raw []byte) obj {
	cfg := f.store("application/vnd.cncf.helm.config.v1+json", []byte("{}"))
	layer := f.store("application/vnd.cncf.helm.chart.content.v1.tar+gzip", raw)
	m := f.manifest(cfg, layer)
	return obj{"reference": m["digest"], "archive": layer["digest"]}
}
func pack(files map[string][]byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for name, b := range files {
		must(w.WriteHeader(&tar.Header{Name: name, Size: int64(len(b)), Mode: 0644}))
		_, e := w.Write(b)
		must(e)
	}
	must(w.Close())
	must(gz.Close())
	return buf.Bytes()
}
func (f *fixture) producer(role, repo, prefix string, now time.Time, q []byte) obj {
	var revision string
	if role == "ux" {
		revision = strings.Repeat("b", 40)
	} else if role == "package" {
		revision = strings.Repeat("c", 40)
	} else {
		revision = strings.Repeat("a", 40)
	}
	src := obj{"repository": repo, "revision": revision}
	if role != "package" {
		q = []byte(`{"outcome":"passed"}`)
	}
	files := map[string][]byte{"qualification.json": q}
	record := obj{"format": "fleetiq-image-publication.v1", "source": obj{"revision": revision, "dirty": false}, "authorization": obj{"actor": "owner", "triggeringActor": "owner", "repository": repo, "revision": revision, "run": 52518610838, "attempt": "2"}, "outcome": "published", "qualification": sum(q)}
	ref := "ghcr.io/" + repo
	builder := ".github/workflows/publish-image.yml"
	if role == "package" {
		builder = ".github/workflows/publish-release.yml"
		charts := obj{}
		for _, name := range []string{"runtime", "data"} {
			c := f.helm(pack(map[string][]byte{"fleetiq-" + name + "/Chart.yaml": []byte("name: fleetiq-" + name)}))
			if name == "runtime" && f.helmManifest != nil {
				cfg := helmFile("config.json")
				layer := helmFile("layer.tgz")
				f.write(sum(cfg)[7:], cfg)
				f.write(sum(layer)[7:], layer)
				other := bytes.Repeat([]byte("x"), len(layer))
				f.write(sum(other)[7:], other)
				c = obj{"reference": f.write(sum(f.helmManifest)[7:], f.helmManifest), "archive": sum(layer)}
			}
			c["reference"] = ref + "/fleetiq-" + name + "@" + c["reference"].(string)
			charts[name] = c
			if f.helmTypes != nil {
				f.helmTypes[c["reference"].(string)] = manifestType
			}
		}
		lock, e := data.Release().ReadFile("tools/manifests/tools.lock.json")
		must(e)
		version := "0.1.0-r" + revision + ".run52518610838.attempt2"
		bom := encode(obj{"format": "fleetiq-release-package.v1", "source": src, "version": version, "qualification": sum(q), "toolchain": sum(lock), "charts": charts})
		files["package-bom.json"] = bom
		envelope := f.helm(pack(map[string][]byte{"fleetiq-release/Chart.yaml": []byte("apiVersion: v2\nname: fleetiq-release\ntype: application\nversion: " + version + "\n"), "fleetiq-release/values.yaml": []byte("{}\n"), "fleetiq-release/release.json": bom}))
		record["bom"] = sum(bom)
		record["archive"] = envelope["archive"]
		record["format"] = "fleetiq-package-publication.v1"
		ref += "/fleetiq-release@" + envelope["reference"].(string)
		if f.helmTypes != nil {
			f.helmTypes[ref] = manifestType
		}
	} else {
		cfg := f.store("application/vnd.oci.image.config.v1+json", encode(obj{"config": obj{"Labels": obj{"org.opencontainers.image.source": "https://github.com/" + repo, "org.opencontainers.image.revision": revision}}}))
		layer := f.store("application/vnd.oci.image.layer.v1.tar+gzip", pack(map[string][]byte{"bin/app": []byte(role)}))
		f.layer = layer["digest"].(string)[7:]
		m := f.manifest(cfg, layer)
		if f.excess {
			layers := []obj{layer}
			for i := range 256 {
				layers = append(layers, f.store(layer["mediaType"].(string), []byte(fmt.Sprint(i))))
			}
			media := m["mediaType"].(string)
			m = f.store(media, encode(obj{"schemaVersion": 2, "mediaType": media, "config": cfg, "layers": layers}))
		}
		m["platform"] = obj{"os": "linux", "architecture": "amd64"}
		const media = "application/vnd.oci.image.index.v1+json"
		idx := f.store(media, encode(obj{"schemaVersion": 2, "mediaType": media, "manifests": []obj{m}}))
		ref += "@" + idx["digest"].(string)
		if role == "backend" {
			inv := encode(obj{"format": "fleetiq-migrations.v1", "checksum_algorithm": "sha384", "migrations": f.release["migrations"]})
			files["migrations.json"] = inv
			record["inventory"] = obj{"count": 1, "digest": sum(inv)}
		}
	}
	record["image"] = ref
	files["publication.json"] = encode(record)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, raw := range files {
		if role == "ux" {
			name = "52518610838-2/" + name
		}
		w, e := z.Create(name)
		must(e)
		_, e = w.Write(raw)
		must(e)
	}
	must(z.Close())
	id := f.write(role+".zip", buf.Bytes())
	f.review["Runs"].(obj)[role] = obj{"Repository": repo, "Revision": revision, "Builder": builder, "Event": "workflow_dispatch", "Branch": "main", "Status": "completed", "Conclusion": "success", "Actor": "owner", "Trigger": "owner", "Merger": "owner", "MergeRevision": revision, "ArtifactName": prefix + "-52518610838-2", "ArtifactDigest": id, "ID": 52518610838, "Attempt": 2, "ArtifactCount": 1, "Maintainers": obj{"owner": "admin"}, "Expires": now.Add(time.Hour)}
	return obj{"source": src, "reference": ref, "publication": obj{"run": 52518610838, "attempt": 2, "artifactDigest": id, "recordDigest": sum(files["publication.json"])}}
}

func create(dir, profile string, qualification []byte) *fixture {
	return createWithHelm(dir, profile, qualification, nil)
}

const manifestType = "application/vnd.oci.image.manifest.v1+json"

func helmFile(name string) []byte {
	raw, e := os.ReadFile(filepath.Join("testdata/helm", name))
	must(e)
	return raw
}
func createWithHelm(dir, profile string, qualification, manifest []byte) *fixture {
	now := time.Now().UTC().Truncate(time.Second)
	f := &fixture{dir: dir, review: obj{"Runs": obj{}}, release: obj{"format": "fleetiq-release.v1", "id": "release-1", "migrations": []obj{{"version": "1", "description": "init", "checksum": strings.Repeat("a", 96)}}}}
	if manifest != nil {
		f.helmManifest = manifest
		f.helmTypes = obj{}
	}
	f.release["images"] = obj{"backend": f.producer("backend", "stanimirivanov/fleetiq-platform", "backend-publication", now, nil), "ux": f.producer("ux", "stanimirivanov/fleetiq-ui", "ux-image-reports", now, nil)}
	f.release["package"] = f.producer("package", "stanimirivanov/fleetiq-deploy", "release-package-reports", now, qualification)
	inputs := obj{"workflowTemplate": nil}
	for _, name := range []string{"infrastructure", "tools", "workflowTemplate"} {
		if name == "workflowTemplate" && profile == "normal" {
			continue
		}
		raw := []byte(name)
		if name == "workflowTemplate" {
			var err error
			raw, err = data.Reviewed().ReadFile("operations/workload-database/base/workflow.yaml")
			must(err)
		}
		inputs[name] = obj{"source": obj{"repository": "stanimirivanov/fleetiq-deploy", "revision": strings.Repeat("c", 40)}, "digest": f.write(name, raw)}
	}
	f.release["inputs"] = inputs
	files := obj{}
	for _, role := range []string{"data", "runtime"} {
		for _, part := range []string{"application", "project"} {
			name := role + "-" + part + ".yaml"
			path := "gitops/local/" + name
			raw, e := data.Release().ReadFile(path)
			must(e)
			files[path] = "100644:" + f.write(name, raw)
		}
		body := "apiVersion: postgresql.cnpg.io/v1\nkind: Cluster\nmetadata: {name: pg, namespace: fleetiq-data}\n"
		if role == "runtime" {
			body = "apiVersion: v1\nkind: Service\nmetadata: {name: app, namespace: fleetiq-apps}\n"
			if profile == "scoped-database" {
				body += "---\napiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata: {name: db, namespace: fleetiq-apps}\n"
			}
		}
		files["releases/active/local/"+role+"/manifests.yaml"] = "100644:" + f.write(role+".yaml", []byte(body))
	}
	rev := strings.Repeat("d", 40)
	phases := []obj{{"name": "activation", "commit": rev, "tree": strings.Repeat("e", 40)}}
	policy := obj{"mode": "install", "execution": "guided", "migration": "none", "backup": "none", "created": now.Add(-time.Minute), "expires": now.Add(time.Hour)}
	if profile == "scoped-database" {
		phases = append([]obj{{"name": "migration", "commit": strings.Repeat("1", 40), "tree": strings.Repeat("2", 40)}}, phases...)
		policy["execution"] = "workflow"
		policy["migration"] = "forward-only"
		policy["backup"] = "required"
	}
	f.candidate = obj{"format": "fleetiq-release-candidate.v1", "releaseId": "release-1", "environment": "local", "clusterUid": "cluster-1", "expectedCurrent": nil, "phases": phases, "policy": policy}
	protection := func() obj {
		return obj{"Ref": "refs/heads/environments/local/active", "Revision": rev, "Tree": strings.Repeat("e", 40), "Complete": true, "PolicyDigest": sum([]byte("protection")), "Protected": true, "EnforceAdmins": true, "Locked": true, "ForcePush": false, "Deletion": false, "ForkSync": false}
	}
	f.review = obj{"Product": "fleetiq", "Profile": profile, "Commit": strings.Repeat("f", 40), "Cluster": "cluster-1", "TargetState": "empty", "Current": nil, "Clean": true, "Reviewed": true, "MaxLifetimeSeconds": 7200, "Observed": now, "ValidUntil": now.Add(30 * time.Minute), "Phases": phases, "Before": protection(), "After": protection(), "Files": files, "Runs": f.review["Runs"]}
	if manifest != nil {
		f.review["HelmTypes"] = f.helmTypes
	}
	return f
}
func (f *fixture) seal() string {
	f.candidate["release"] = f.write("release.json", encode(f.release))
	f.review["Candidate"] = f.write("candidate.json", encode(f.candidate))
	return f.write("review.json", encode(f.review))
}

func TestInstalledCandidate(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "fleetiq-deploy")
	if out, e := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", exe, "../../cmd/fleetiq-deploy").CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	for _, profile := range []string{"normal", "scoped-database"} {
		t.Run(profile, func(t *testing.T) {
			f := create(t.TempDir(), profile, encode(packageReceipt()))
			pin := f.seal()
			runInstalled := func(t *testing.T, dir, pin string, accept bool) string {
				cmd := exec.Command(exe, "verify", "candidate", dir, pin)
				cmd.Dir = t.TempDir()
				cmd.Env = []string{"PATH="}
				var diag bytes.Buffer
				cmd.Stderr = &diag
				out, e := cmd.Output()
				if accept && (e != nil || diag.Len() != 0) || !accept && (e == nil || cmd.ProcessState.ExitCode() != 1 || len(out) > 0) {
					t.Fatalf("accept=%v %v %s %s", accept, e, out, diag.String())
				}
				return string(out)
			}
			invoke := func(pin string, accept bool) string { return runInstalled(t, f.dir, pin, accept) }
			baseline := invoke(pin, true)
			verifytest.CheckDelivery(t, exe, 0, "verify", "candidate", f.dir, pin)
			t.Run("Helm431", func(t *testing.T) {
				raw := helmFile("manifest.json")
				if sum(raw) != "sha256:5a81a92ba7742ebc4a467e18992e8192b9b46f3d5f4245cc23d3d5b039f327f3" {
					t.Fatal("Helm capture changed")
				}
				makeBundle := func(raw []byte) *fixture { return createWithHelm(t.TempDir(), profile, encode(packageReceipt()), raw) }
				h := makeBundle(raw)
				pin := h.seal()
				before := runInstalled(t, h.dir, pin, true)
				restore := func() {
					if h.seal() != pin || runInstalled(t, h.dir, pin, true) != before {
						t.Fatal("Helm restoration drift")
					}
				}
				for _, file := range []string{"manifest.json", "layer.tgz", "config.json"} {
					b := helmFile(file)
					h.write(sum(b)[7:], append(b, ' '))
					runInstalled(t, h.dir, pin, false)
					h.write(sum(b)[7:], b)
					restore()
				}
				ref := "ghcr.io/stanimirivanov/fleetiq-deploy/fleetiq-runtime@" + sum(raw)
				delete(h.review, "HelmTypes")
				runInstalled(t, h.dir, h.seal(), false)
				h.review["HelmTypes"] = h.helmTypes
				delete(h.helmTypes, ref)
				runInstalled(t, h.dir, h.seal(), false)
				h.helmTypes[ref] = "application/json"
				runInstalled(t, h.dir, h.seal(), false)
				h.helmTypes[ref] = manifestType
				restore()
				for name, invalid := range map[string][]byte{
					"empty":      bytes.Replace(raw, []byte("{"), []byte(`{"mediaType":"",`), 1),
					"null":       bytes.Replace(raw, []byte("{"), []byte(`{"mediaType":null,`), 1),
					"conflict":   bytes.Replace(raw, []byte("{"), []byte(`{"mediaType":"application/json",`), 1),
					"layer":      bytes.Replace(raw, []byte(sum(helmFile("layer.tgz"))), []byte(sum(bytes.Repeat([]byte("x"), len(helmFile("layer.tgz"))))), 1),
					"size":       bytes.Replace(raw, []byte(`"size":62`), []byte(`"size":61`), 1),
					"layer type": bytes.Replace(raw, []byte("chart.content"), []byte("chart.other"), 1),
					"duplicate":  bytes.Replace(raw, []byte("{"), []byte(`{"schemaVersion":2,`), 1),
				} {
					t.Run(name, func(t *testing.T) { bad := makeBundle(invalid); runInstalled(t, bad.dir, bad.seal(), false) })
				}
				restore()
			})
			var receipt obj
			must(json.Unmarshal([]byte(baseline), &receipt))
			if receipt["profile"] != profile || receipt["review"] != pin || receipt["release"] != f.candidate["release"] || receipt["activation"] != "not-performed" || receipt["publication"] != "not-performed" || receipt["liveAdmission"] != "not-performed" {
				t.Fatal(baseline)
			}
			restored := func() {
				if f.seal() != pin || invoke(pin, true) != baseline {
					t.Fatal("restoration drift")
				}
			}
			for name, raw := range rejectedReceipts() {
				t.Run(name, func(t *testing.T) {
					bad := create(t.TempDir(), profile, raw)
					runInstalled(t, bad.dir, bad.seal(), false)
				})
				restored()
			}
			for _, name := range []string{"runtime-project.yaml", "data.yaml", "candidate.json", "release.json", "ux.zip", "package.zip", f.layer} {
				raw, e := os.ReadFile(filepath.Join(f.dir, name))
				must(e)
				f.write(name, append(raw, 10))
				invoke(pin, false)
				f.write(name, raw)
				restored()
			}
			mutate := func(o obj, k string, v any) {
				old := o[k]
				o[k] = v
				invoke(f.seal(), false)
				o[k] = old
				restored()
			}
			invoke("sha256:"+strings.Repeat("0", 64), false)
			restored()
			file := filepath.Join(f.dir, "ux.zip")
			must(os.Rename(file, file+".saved"))
			must(os.Symlink("ux.zip.saved", file))
			invoke(pin, false)
			must(os.Remove(file))
			must(os.Rename(file+".saved", file))
			restored()
			dir := f.dir
			f.dir = filepath.Join(t.TempDir(), "link")
			must(os.Symlink(dir, f.dir))
			invoke(pin, false)
			f.dir = dir
			restored()
			delete(f.review, "Current")
			invoke(f.seal(), false)
			f.review["Current"] = nil
			restored()
			runs := f.review["Runs"].(obj)
			images := f.release["images"].(obj)
			run, image := runs["backend"], images["backend"]
			originalZIP, e := os.ReadFile(filepath.Join(f.dir, "backend.zip"))
			must(e)
			f.excess = true
			images["backend"] = f.producer("backend", "stanimirivanov/fleetiq-platform", "backend-publication", time.Now(), nil)
			invoke(f.seal(), false)
			runs["backend"], images["backend"] = run, image
			f.excess = false
			f.write("backend.zip", originalZIP)
			restored()
			mutate(runs["backend"].(obj), "ID", 52518610839)
			mutate(f.review, "Product", "perfeng")
			mutate(f.review, "Reviewed", false)
			mutate(f.review["After"].(obj), "Tree", strings.Repeat("1", 40))
			mutate(f.review, "TargetState", "recovery-required")
			if profile == "scoped-database" {
				in := f.release["inputs"].(obj)["workflowTemplate"].(obj)
				original := in["digest"]
				in["digest"] = f.write("workflowTemplate", []byte("other"))
				invoke(f.seal(), false)
				raw, e := data.Reviewed().ReadFile("operations/workload-database/base/workflow.yaml")
				must(e)
				f.write("workflowTemplate", raw)
				in["digest"] = original
				restored()
			}
			mutate(f.review["After"].(obj), "Locked", false)
			mutate(f.review["After"].(obj), "Revision", strings.Repeat("9", 40))
			mutate(f.review["Before"].(obj), "Ref", "refs/heads/main")
			mutate(f.review["Runs"].(obj)["backend"].(obj), "Builder", "other.yml")
			mutate(f.review["Runs"].(obj)["ux"].(obj), "Expires", time.Now().Add(-time.Hour))
			mutate(f.review["Runs"].(obj), "ux", nil)
			mutate(f.release["package"].(obj), "reference", "ghcr.io/stanimirivanov/fleetiq-deploy/fleetiq-release:latest")
			mutate(f.release["images"].(obj)["backend"].(obj)["source"].(obj), "revision", strings.Repeat("4", 40))
			mutate(f.release["migrations"].([]obj)[0], "checksum", strings.Repeat("b", 96))
		})
	}
}

func packageReceipt() obj {
	artifacts := obj{}
	for i, role := range []string{"runtime", "data", "envelope"} {
		artifacts[role] = obj{"archive": "sha256:" + strings.Repeat(string("abc"[i]), 64), "oci": "sha256:" + strings.Repeat(string("def"[i]), 64)}
	}
	measurements := obj{
		"qualificationDigest": "sha256:dea32695db5ff48ecd81ed663b43cb6e6767abff8ca9ac3e4810be260f6d46d7",
		"charts":              2, "activation": "not-performed", "artifacts": artifacts,
		"package":        "127.0.0.1:12345/fleetiq-deploy/fleetiq-release@" + artifacts["envelope"].(obj)["oci"].(string),
		"renderCompared": true, "missingRejected": true, "overwriteRejected": true, "retagObserved": true, "digestPreserved": true,
	}
	return obj{
		"schemaVersion": 1, "head": strings.Repeat("c", 40), "group": "packages", "outcome": "passed",
		"sourceBefore": strings.Repeat("a", 64), "sourceAfter": strings.Repeat("a", 64),
		"started": "2026-01-01T00:00:00Z", "finished": "2026-01-01T00:01:00Z",
		"checks": []obj{
			{"name": "toolchain", "outcome": "passed"}, {"name": "policy", "outcome": "passed"},
			{"name": "release-contracts", "outcome": "passed"}, {"name": "oci-packages", "outcome": "passed", "measurements": measurements},
		},
	}
}

func rejectedReceipts() map[string][]byte {
	good := packageReceipt()
	checks := good["checks"].([]obj)
	measurements := checks[3]["measurements"].(obj)
	pilot := obj{"revision": good["head"], "inputDigest": sum([]byte("pilot")), "artifacts": measurements["artifacts"],
		"checks": obj{"emptyCatalog": true, "archives": true, "renders": true, "missing": true, "overwrite": true, "retag": true}}
	cases := map[string][]byte{
		"reproduced":    []byte(`{"outcome":"passed","schemaVersion":1,"head":"ffffffffffffffffffffffffffffffffffffffff","group":"structural","sourceBefore":"a","sourceAfter":"b","checks":[]}`),
		"outcome-only":  []byte(`{"outcome":"passed"}`),
		"pilot":         encode(pilot),
		"duplicate-key": append([]byte(`{"group":"structural",`), encode(good)[1:]...),
	}
	change := func(name string, m obj, key string, value any) {
		old := m[key]
		m[key] = value
		cases[name] = encode(good)
		m[key] = old
	}
	for key, value := range (obj{"schemaVersion": 2, "head": strings.Repeat("f", 40), "group": "structural", "outcome": "failed", "sourceBefore": strings.Repeat("b", 64), "sourceAfter": nil, "started": nil, "finished": "2025-01-01T00:00:00Z"}) {
		change(key, good, key, value)
	}
	missingFinish := packageReceipt()
	missingFinish["started"] = "0000-01-01T00:00:00Z"
	delete(missingFinish, "finished")
	cases["missing-finish"] = encode(missingFinish)
	change("future", good, "finished", "9999-01-01T00:00:00Z")
	change("missing-check", good, "checks", checks[:3])
	change("order", good, "checks", []obj{checks[1], checks[0], checks[2], checks[3]})
	change("duplicate-check", checks[1], "name", "toolchain")
	for _, check := range checks {
		change(check["name"].(string), check, "outcome", "failed")
	}
	change("missing-measurements", checks[3], "measurements", nil)
	for key, value := range (obj{"charts": 1, "qualificationDigest": sum([]byte("changed")), "activation": "performed", "package": "other", "renderCompared": false, "missingRejected": false, "overwriteRejected": false, "retagObserved": false, "digestPreserved": false}) {
		change(key, measurements, key, value)
	}
	artifacts := measurements["artifacts"].(obj)
	change("duplicate-artifact", artifacts, "runtime", artifacts["data"])
	return cases
}
