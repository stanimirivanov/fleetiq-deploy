//go:build native

package qualification

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A loopback protocol fixture for the real Helm client. No Docker or
// Kubernetes acceptance is inferred from this deliberately small store.
func TestHelmRoundTrip(t *testing.T) {
	receipt, err := os.ReadFile("../verification/testdata/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	b, id, err := Bundle(strings.Repeat("a", 40), receipt)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	objects := map[string][]byte{}
	var serial int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		p := r.URL.Path
		switch {
		case p == "/v2/":
			return
		case p == "/v2/_catalog":
			if len(objects) > 0 {
				fmt.Fprint(w, `{"repositories":["used"]}`)
			} else {
				fmt.Fprint(w, `{"repositories":[]}`)
			}
			return
		case r.Method == "POST":
			serial++
			w.Header().Set("Location", fmt.Sprintf("%s%d", p, serial))
			w.WriteHeader(202)
		case r.Method == "PUT" || r.Method == "PATCH":
			body, _ := io.ReadAll(r.Body)
			base, _, upload := strings.Cut(p, "/blobs/uploads/")
			if upload {
				body = append(objects[p], body...)
				if r.Method == "PATCH" {
					objects[p] = body
					w.Header().Set("Location", p)
					w.Header().Set("Range", fmt.Sprintf("0-%d", len(body)-1))
					w.WriteHeader(202)
					return
				}
				p = base + "/blobs/" + r.URL.Query().Get("digest")
			} else {
				base, _, _ = strings.Cut(p, "/manifests/")
				objects[base+"/manifests/"+digest(body)] = body
			}
			objects[p] = body
			w.Header().Set("Docker-Content-Digest", digest(body))
			w.Header().Set("Location", p)
			w.WriteHeader(201)
		case r.Method == "DELETE":
			delete(objects, p)
			w.WriteHeader(202)
		default:
			body, ok := objects[p]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			if strings.Contains(p, "/manifests/") {
				w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			}
			w.Header().Set("Docker-Content-Digest", digest(body))
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.Write(body)
		}
	}))
	defer server.Close()
	helm := filepath.Join(os.Getenv("FLEETIQ_MANIFEST_TOOLS"), "helm")
	run := func() ([]byte, error) { return verify(t.Context(), b, id, helm, server.Listener.Addr().String()) }
	raw, err := run()
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Checks    map[string]bool `json:"checks"`
		Artifacts map[string]any  `json:"artifacts"`
	}
	if json.Unmarshal(raw, &got) != nil || len(got.Checks) != 6 || len(got.Artifacts) != 3 {
		t.Fatal(string(raw))
	}
	for _, name := range []string{"emptyCatalog", "archives", "renders", "missing", "overwrite", "retag"} {
		if !got.Checks[name] {
			t.Fatal(name)
		}
	}
	if out, err := run(); err == nil || len(out) != 0 {
		t.Fatal("warm catalog passed")
	}
}

func TestRestrictedJob(t *testing.T) {
	chart := "../../charts/fleetiq-oci-qualification-draft"
	pin, err := os.ReadFile(chart + "/go-verifier.digest")
	if err != nil {
		t.Fatal(err)
	}
	image := "registry.invalid/fleetiq@" + strings.TrimSpace(string(pin))
	raw := []byte("reviewed")
	render := func(image string, extra ...string) (string, error) {
		args := []string{"template", "pilot", chart, "-n", "oci-qualification", "--set", "goVerifier=true", "--set-string", "runName=pilot,verifierImage=" + image + ",inputDigest=" + digest(raw)}
		b, err := exec.Command(filepath.Join(os.Getenv("FLEETIQ_MANIFEST_TOOLS"), "helm"), append(args, extra...)...).CombinedOutput()
		return string(b), err
	}
	if _, err := render(image + "0"); err == nil {
		t.Fatal("unreviewed image")
	}
	job, err := render(image)
	if err != nil {
		t.Fatal(job)
	}
	for _, part := range []string{"/oci-verifier", image, "activeDeadlineSeconds: 300", "ttlSecondsAfterFinished: 600", "automountServiceAccountToken: false", "runAsNonRoot: true", "memory: 192Mi", "127.0.0.1:5000/v2/", "/var/lib/registry, readOnly: true", "sizeLimit: 128Mi", digest(raw)} {
		if !strings.Contains(job, part) {
			t.Fatal(part)
		}
	}
	if strings.Count(job, "readOnlyRootFilesystem: true") != 2 || strings.Contains(job, "node,") {
		t.Fatal(job)
	}
	file := filepath.Join(t.TempDir(), "inputs")
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	uid := "12345678-1234-1234-1234-123456789abc"
	cm, err := render(image, "--set-string", "jobUID="+uid, "--set-file", "reviewedBundle="+file)
	if err != nil || !strings.Contains(cm, uid) || !strings.Contains(cm, "immutable: true") || !strings.Contains(cm, "inmemory: {}") || !strings.Contains(cm, "enabled: true") || !strings.Contains(cm, "addr: 127.0.0.1:5000") {
		t.Fatal(cm)
	}
}
