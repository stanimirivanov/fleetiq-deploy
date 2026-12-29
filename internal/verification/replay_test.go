package verification_test

import (
	_ "embed"
	v "github.com/stanimirivanov/fleetiq-deploy/internal/verification"
	"strings"
	"testing"
)

//go:embed testdata/manifest.json
var manifest string

//go:embed testdata/qualification.json
var ordered string

const qualification = "dea32695db5ff48ecd81ed663b43cb6e6767abff8ca9ac3e4810be260f6d46d7"

func source() v.Source {
	return v.Source{Head: head, Index: "index\x00", Paths: "b\x00a\x00", Files: map[string][]byte{"a": []byte("A"), "b": []byte("B")}}
}

func TestRecordedCaller(t *testing.T) {
	for group, names := range v.Groups() {
		t.Run(group, func(t *testing.T) {
			calls, snapshots := recording(group, names)
			run := func(pass bool) v.Report {
				t.Helper()
				report := v.Replay(group, head, snapshots, calls)
				if report.Completed(group, head) != pass || (report.Outcome == "passed") != pass {
					t.Fatalf("unexpected report %+v", report)
				}
				return report
			}
			run(true)
			for i, c := range calls {
				calls[i].Status = "failed"
				r := run(false)
				if len(r.Checks) == 0 || r.Checks[len(r.Checks)-1].Outcome != "failed" || r.Consumed != i+1 {
					t.Fatalf("continued after %s: %+v", c.Name, r)
				}
				calls[i] = c
				run(true)
				if c.Output != "" || c.Qualification != "" {
					calls[i].Output = "altered"
					calls[i].Qualification = "wrong"
					run(false)
					calls[i] = c
					run(true)
				}
				calls[i].Name = "unregistered"
				run(false)
				calls[i] = c
				run(true)
			}
			for i := 1; i < len(snapshots); i++ {
				snapshots[i].Files["a"] = []byte("altered")
				r := run(false)
				if group == "packages-kubernetes" && i == 1 && r.Consumed != len(calls)-1 {
					t.Fatal("submission reached after drift")
				}
				snapshots[i] = source()
				run(true)
			}
			saved := calls
			calls = calls[:len(calls)-1]
			run(false)
			calls = saved
			run(true)
			calls = append(calls, calls[0])
			run(false)
		})
	}
}

func recording(group string, names []string) ([]v.Response, []v.Source) {
	var calls []v.Response
	for _, name := range names {
		if name == "oci-packages" || name == "manifests" {
			calls = append(calls, v.Response{Name: "manifests", Status: "passed", Output: manifest})
		}
		if name != "manifests" {
			response := v.Response{Name: name, Status: "passed"}
			if strings.HasPrefix(name, "oci-") {
				response.Qualification = qualification
			}
			calls = append(calls, response)
		}
	}
	snapshots := []v.Source{source(), source()}
	if group == "packages-kubernetes" {
		snapshots = append(snapshots, source())
	}

	return calls, snapshots
}

func TestRecordedVerdict(t *testing.T) {
	event := v.Event{Name: "workflow_dispatch", Ref: "refs/heads/main", Source: head, SHA: head}
	git := func(args ...string) (string, error) { return head, nil }
	evidence := v.Evidence{Plan: "success", Harness: "success", Packages: "success", Build: "success", Qualification: "success", Image: "456", Receipts: map[string]string{}}
	jobs := map[string]v.Job{}
	for _, group := range []string{"structural", "packages", "docker", "product", "simulator", "development"} {
		calls, sources := recording(group, v.Groups()[group])
		r := v.Replay(group, head, sources, calls)
		job := recordedJob(r)
		if group == "structural" || group == "packages" {
			job.Images = v.Images{}
		}
		jobs[group] = job
		if group != "structural" && group != "packages" {
			evidence.Receipts[group] = evidence.Image
		}
	}
	check := func(want bool) {
		t.Helper()
		if event.Accepts(git, evidence, jobs) != want {
			t.Fatal("unexpected recorded verdict")
		}
	}
	check(true)
	evidence.Receipts["extra"] = "456"
	check(false)
	delete(evidence.Receipts, "extra")
	check(true)
	for _, tc := range []struct{ group, old, new string }{
		{"structural", ordered, manifest}, {"structural", "not-performed", "performed"},
		{"packages", qualification, strings.Repeat("a", 64)},
		{"packages", "sha256:" + qualification, qualification},
		{"packages", `"renderCompared":true`, `"renderCompared":false`},
		{"packages", "127.0.0.1", "example.org"},
		{"packages", "runtime", "other"},
		{"packages", "digestPreserved", "missing"},
	} {
		saved := jobs[tc.group]
		bad := saved
		bad.Verifier = strings.Replace(bad.Verifier, tc.old, tc.new, 1)
		jobs[tc.group] = bad
		check(false)
		jobs[tc.group] = saved
		check(true)
	}
	original := jobs["product"]
	changed := original
	changed.Images.ArtifactID = "123"
	jobs["product"] = changed
	check(false)
	jobs["product"] = original
	check(true)
	for group, saved := range jobs {
		delete(jobs, group)
		check(false)
		for _, breakJob := range []func(*v.Job){
			func(j *v.Job) { j.Verifier = "" },
			func(j *v.Job) { j.Summary = "" },
			func(j *v.Job) { j.Verifier = strings.Replace(j.Verifier, head, strings.Repeat("b", 40), 1) },
			func(j *v.Job) { j.Summary = strings.Replace(j.Summary, "success", "failure", 1) },
			func(j *v.Job) { j.Summary = strings.Replace(j.Summary, "{", `{"outcome":"failed",`, 1) },
			func(j *v.Job) { j.Verifier = strings.Replace(j.Verifier, "toolchain", "unknown", 1) },
			func(j *v.Job) { j.Verifier = strings.Replace(j.Verifier, "01.000Z", "03.000Z", 1) },
			func(j *v.Job) {
				j.Report.SourceBefore = strings.Repeat("f", 64)
				j.Report.SourceAfter = j.Report.SourceBefore
				j.Verifier = recordedJob(j.Report).Verifier
			},
			func(j *v.Job) { j.Status = "cancelled" },
			func(j *v.Job) { j.Upload = "failure" },
			func(j *v.Job) { j.Report.SchemaVersion++ },
			func(j *v.Job) { j.Report.SourceBefore = "" },
			func(j *v.Job) { j.Report.Group = "unknown" },
			func(j *v.Job) { j.Report.Head = strings.Repeat("c", 40) },
			func(j *v.Job) { j.Report.Checks = j.Report.Checks[1:] },
			func(j *v.Job) { j.Report.Checks[0].Outcome = "failed" },
			func(j *v.Job) { j.Report.Checks[0], j.Report.Checks[1] = j.Report.Checks[1], j.Report.Checks[0] },
		} {
			bad := saved
			bad.Report.Checks = append([]v.Check(nil), saved.Report.Checks...)
			breakJob(&bad)
			jobs[group] = bad
			check(false)
			jobs[group] = saved
			check(true)
		}
	}
}

func TestFingerprint(t *testing.T) {
	s := source()
	const want = "918baf314a6b5292b2a2f1c65c752bf5a5eb4033ef747f751d8da9b6c9b4f352"
	if s.Fingerprint() != want {
		t.Fatal("wrong byte framing")
	}
	s.Paths = "a\x00b\x00"
	if s.Fingerprint() != want {
		t.Fatal("path enumeration order changed fingerprint")
	}
	s.Index = "other\x00"
	if s.Fingerprint() == want {
		t.Fatal("index ignored")
	}
	delete(s.Files, "b")
	if s.Fingerprint() != "" {
		t.Fatal("missing file accepted")
	}
}

// Synthetic verify.mjs and ci-evidence.mjs wire records from one job.
func recordedJob(r v.Report) v.Job {
	var checks []string
	for _, c := range r.Checks {
		measurement := ""
		switch c.Name {
		case "manifests":
			measurement = `,"measurements":` + ordered
		case "oci-packages":
			measurement = packageMeasurement()
		}
		checks = append(checks, `{"name":"`+c.Name+`","outcome":"passed"`+measurement+`}`)
	}
	return v.Job{Images: images(), Status: "success", Upload: "success", Report: r,
		Verifier: `{"schemaVersion":1,"group":"` + r.Group + `","started":"2026-12-29T08:00:00.000Z","finished":"2026-12-29T08:00:01.000Z","outcome":"passed","head":"` + head + `","sourceBefore":"` + r.SourceBefore + `","sourceAfter":"` + r.SourceAfter + `","checks":[` + strings.Join(checks, ",") + `]}`,
		Summary:  `{"schemaVersion":1,"group":"ci-` + r.Group + `","finished":"2026-12-29T08:00:02.000Z","jobStatus":"success","verification":"passed","outcome":"passed"}`}
}

func packageMeasurement() string {
	var artifacts []string
	var envelope string
	for i, role := range []string{"runtime", "data", "envelope"} {
		envelope = "sha256:" + strings.Repeat(string("abc"[i]), 64)
		archive := "sha256:" + strings.Repeat(string("def"[i]), 64)
		artifacts = append(artifacts, `"`+role+`":{"archive":"`+archive+`","oci":"`+envelope+`"}`)
	}
	return `,"measurements":{"qualificationDigest":"sha256:` + qualification + `","activation":"not-performed","charts":2,
 "package":"127.0.0.1:12345/fleetiq-deploy/fleetiq-release@` + envelope + `","artifacts":{` + strings.Join(artifacts, ",") + `},
 "renderCompared":true,"missingRejected":true,"overwriteRejected":true,"retagObserved":true,"digestPreserved":true}`
}

func TestRetainedPRVerdict(t *testing.T) {
	base, tip := strings.Repeat("b", 40), strings.Repeat("c", 40)
	event := v.Event{Name: "pull_request", SHA: head, Base: base, Tip: tip}
	for _, tc := range []struct {
		path     string
		selected []string
	}{
		{"README.md", nil}, {"local/demo/dev.yaml", []string{"development"}}, {"go.mod", []string{"docker", "product", "simulator", "development"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			git := func(args ...string) (string, error) {
				switch args[0] {
				case "rev-parse":
					return head, nil
				case "rev-list":
					return head + " " + base + " " + tip, nil
				case "diff":
					return "M\x00" + tc.path + "\x00", nil
				}
				t.Fatalf("unexpected request %v", args)
				return "", nil
			}
			results := v.Evidence{Plan: "success", Harness: "success", Packages: "success", Build: "skipped", Qualification: "skipped", Receipts: map[string]string{}}
			jobs := map[string]v.Job{}
			for _, group := range append([]string{"structural", "packages"}, tc.selected...) {
				calls, sources := recording(group, v.Groups()[group])
				job := recordedJob(v.Replay(group, head, sources, calls))
				if group == "structural" || group == "packages" {
					job.Images = v.Images{}
				} else {
					results.Build, results.Qualification, results.Image = "success", "success", "456"
					results.Receipts[group] = results.Image
				}
				jobs[group] = job
			}
			check := func(want bool) {
				t.Helper()
				if event.Accepts(git, results, jobs) != want {
					t.Fatal("wrong PR verdict")
				}
			}
			check(true)
			if len(tc.selected) == 0 {
				results.Image = "456"
				check(false)
				results.Image = ""
				check(true)
			} else {
				delete(results.Receipts, "development")
				check(false)
				results.Receipts["development"] = "456"
				check(true)
			}
			results.Receipts["unselected"] = "456"
			check(false)
			delete(results.Receipts, "unselected")
			check(true)
		})
	}
}
