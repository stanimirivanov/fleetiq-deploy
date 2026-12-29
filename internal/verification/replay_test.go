package verification_test

import (
	_ "embed"
	v "github.com/stanimirivanov/fleetiq-deploy/internal/verification"
	"strings"
	"testing"
)

//go:embed testdata/manifest.json
var manifest string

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
		jobs[group] = v.Job{Images: images(), Status: "success", Upload: "success", Report: r}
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
