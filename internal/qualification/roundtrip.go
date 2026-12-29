package qualification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/stanimirivanov/deployment-primitives/archive"
	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
	"github.com/stanimirivanov/fleetiq-deploy/internal/release"
)

type artifact struct {
	Archive string `json:"archive"`
	OCI     string `json:"oci"`
}
type result struct {
	Revision    string              `json:"revision"`
	InputDigest string              `json:"inputDigest"`
	Artifacts   map[string]artifact `json:"artifacts"`
	Checks      map[string]bool     `json:"checks"`
}

type publication struct {
	version   string
	artifacts map[string]artifact
	inventory []byte
}

func (f fixture) run(args ...string) ([]byte, error) {
	cmd := exec.CommandContext(f.ctx, f.helm, args...)
	cmd.Dir = f.dir
	cmd.Env = []string{"HOME=" + f.dir, "TMPDIR=" + f.dir, "HELM_PLUGINS=" + f.dir + "/no-plugins"}
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("helm %s failed", args[0])
	}
	return b, nil
}

func (f fixture) render(chart, role string, qualified bool) ([]byte, error) {
	ns := "fleetiq-data"
	if role == "runtime" {
		ns = "fleetiq-local"
	}
	args := []string{"template", "fleetiq", chart, "--namespace", ns, "--kube-version", "1.35.0", "--values", "environments/local-preview/" + role + ".yaml"}
	if qualified {
		args = append(args, "--values", "environments/qualified-local-preview/"+role+".yaml")
	}
	b, err := f.run(args...)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return nil, incomplete
	}
	return b, nil
}

var mismatch = errors.New("source render differs")

func (f fixture) pull(role string, a artifact, inventory []byte) error {
	if err := f.graph(role, a); err != nil {
		return err
	}
	dest, err := os.MkdirTemp(f.dir, "cold-")
	if err != nil {
		return err
	}
	if _, err = f.run("pull", "oci://"+f.host+"/"+repo(role)+"@"+a.OCI, "--destination", dest, "--content-cache", dest+"-cache", "--plain-http"); err != nil {
		return err
	}
	entries, err := os.ReadDir(dest)
	if err != nil || len(entries) != 1 || !entries[0].Type().IsRegular() || !strings.HasSuffix(entries[0].Name(), ".tgz") {
		return incomplete
	}
	path := filepath.Join(dest, entries[0].Name())
	raw, err := os.ReadFile(path)
	if err != nil || digest(raw) != a.Archive {
		return incomplete
	}
	if role == "envelope" {
		b, err := f.run("template", "inventory", path)
		if err != nil || len(bytes.TrimSpace(b)) != 0 {
			return incomplete
		}
		files := map[string][]byte{}
		limits := archive.Limits{Format: archive.TarGzip, Compressed: 4 << 20, Expanded: 8 << 20, Entry: 2 << 20, Members: 3}
		err = archive.Walk(f.ctx, bytes.NewReader(raw), limits, func(name string, b []byte) error { files[name] = b; return nil })
		if err != nil || len(files) != 3 || !bytes.Equal(files["fleetiq-release/release.json"], inventory) {
			return incomplete
		}
		return nil
	}
	for _, qualified := range []bool{false, true} {
		want, err := f.render("charts/fleetiq-"+role, role, qualified)
		if err != nil {
			return err
		}
		got, err := f.render(path, role, qualified)
		if err != nil {
			return err
		}
		if !bytes.Equal(want, got) {
			return mismatch
		}
	}
	return nil
}

func (f fixture) absent(role, tag string) error {
	_, err := f.request("HEAD", manifestPath(role)+tag, nil, 404)
	return err
}

func (f fixture) publish(run string) (publication, error) {
	p := publication{version: "0.1.0-r" + f.input.Revision + ".run" + run + ".attempt1", artifacts: map[string]artifact{}}
	charts := map[string]any{}
	for _, role := range []string{"runtime", "data", "envelope"} {
		name := filepath.Base(repo(role))
		chart := "charts/" + name
		if role == "envelope" {
			bom := map[string]any{"format": "fleetiq-release-package.v1", "source": map[string]string{"repository": "stanimirivanov/fleetiq-deploy", "revision": f.input.Revision}, "version": p.version, "toolchain": digest([]byte(f.input.Files[lockPath])), "qualification": digest(f.input.Qualification), "charts": charts}
			raw, err := json.Marshal(bom, json.Deterministic(true))
			if err != nil || !release.ValidatePackageBOM(raw) {
				return p, incomplete
			}
			p.inventory = append(raw, '\n')
			chart = "fleetiq-release-" + run
			meta := "apiVersion: v2\nname: fleetiq-release\ntype: application\nversion: " + p.version + "\n"
			if err := stage(f.dir, map[string]string{chart + "/Chart.yaml": meta, chart + "/values.yaml": "{}\n", chart + "/release.json": string(p.inventory)}); err != nil {
				return p, err
			}
		}
		if f.absent(role, p.version) != nil {
			return p, incomplete
		}
		if _, err := f.run("package", chart, "--version", p.version); err != nil {
			return p, err
		}
		file := name + "-" + p.version + ".tgz"
		raw, err := os.ReadFile(filepath.Join(f.dir, file))
		if err != nil {
			return p, err
		}
		if _, err = f.run("push", file, "oci://"+f.host+"/fleetiq-deploy", "--plain-http"); err != nil {
			return p, err
		}
		manifest, err := f.request("GET", manifestPath(role)+p.version, nil, 200)
		if err != nil {
			return p, err
		}
		a := artifact{digest(raw), digest(manifest)}
		if err = f.pull(role, a, p.inventory); err != nil {
			return p, err
		}
		p.artifacts[role] = a
		charts[role] = map[string]string{"reference": f.host + "/" + repo(role) + "@" + a.OCI, "archive": a.Archive}
	}
	return p, nil
}

func (f fixture) controls(x publication) error {
	runtime := manifestPath("runtime")
	if f.absent("runtime", x.version) != occupied {
		return incomplete
	}
	if _, err := f.request("HEAD", runtime+x.version, nil, 200); err != nil {
		return err
	}
	if _, err := f.request("GET", runtime+"sha256:"+strings.Repeat("0", 64), nil, 404); err != nil {
		return err
	}
	marker := "charts/fleetiq-runtime/templates/qualification-marker.yaml"
	if err := stage(f.dir, map[string]string{marker: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: qualification-y\n"}); err != nil {
		return err
	}
	y, err := f.publish("2")
	if err != nil {
		return err
	}
	for _, role := range []string{"envelope", "runtime"} {
		path := manifestPath(role)
		replacement := y.artifacts[role].OCI
		raw, err := f.request("GET", path+replacement, nil, 200)
		if err != nil || digest(raw) != replacement || replacement == x.artifacts[role].OCI {
			return incomplete
		}
		if _, err = f.request("PUT", path+x.version, raw, 201); err != nil {
			return err
		}
		observed, err := f.request("GET", path+x.version, nil, 200)
		if err != nil || digest(observed) != replacement {
			return incomplete
		}
	}
	if f.pull("runtime", x.artifacts["runtime"], nil) != mismatch {
		return incomplete
	}
	if err = os.Remove(filepath.Join(f.dir, marker)); err != nil {
		return err
	}
	for _, role := range []string{"envelope", "runtime", "data"} {
		if err = f.pull(role, x.artifacts[role], x.inventory); err != nil {
			return err
		}
	}
	selected := runtime + x.artifacts["runtime"].OCI
	if _, err = f.request("DELETE", selected, nil, 202); err != nil {
		return err
	}
	if f.pull("runtime", x.artifacts["runtime"], nil) != missing {
		return incomplete
	}
	if err = stage(f.dir, map[string]string{marker: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: qualification-y\n"}); err != nil {
		return err
	}
	for _, role := range []string{"envelope", "runtime", "data"} {
		if err = f.pull(role, y.artifacts[role], y.inventory); err != nil {
			return err
		}
	}
	return nil
}

func stage(dir string, files map[string]string) error {
	for name, contents := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.WriteString(file, contents)
		if file.Close() != nil || err != nil {
			return incomplete
		}
	}
	return nil
}

func verify(ctx context.Context, b []byte, id, helm, host string) (out []byte, err error) {
	in, err := Check(b, id)
	if err != nil {
		return nil, err
	}
	lock, err := manifests.ParseLock([]byte(in.Files[lockPath]))
	if err != nil {
		return nil, err
	}
	tools, err := lock.Inputs("linux", "amd64")
	if err != nil {
		return nil, err
	}
	binary, err := os.Open(helm)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(binary, 256<<20+1))
	if binary.Close() != nil || err != nil || n > 256<<20 {
		return nil, incomplete
	}
	pinned := false
	for _, tool := range tools {
		if tool.Name == "helm" && fmt.Sprintf("%x", h.Sum(nil)) == tool.SHA256 {
			pinned = true
		}
	}
	if !pinned {
		return nil, incomplete
	}
	dir, err := os.MkdirTemp("", "oci-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			out, err = nil, incomplete
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 240*time.Second)
	defer cancel()
	f := fixture{ctx, registryClient(), host, dir, helm, in}
	defer f.client.CloseIdleConnections()
	if !f.empty() {
		return nil, incomplete
	}
	if err = stage(dir, in.Files); err != nil {
		return nil, err
	}
	x, err := f.publish("1")
	if err != nil {
		return nil, err
	}
	if err = f.controls(x); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, incomplete
	}
	raw, err := json.Marshal(result{in.Revision, id, x.artifacts, requiredChecks}, json.Deterministic(true))
	if err != nil || !MatchesResult(string(raw), in.Revision, id) {
		return nil, incomplete
	}
	return raw, nil
}

var requiredChecks = map[string]bool{"emptyCatalog": true, "archives": true, "renders": true, "missing": true, "overwrite": true, "retag": true}

// VerifyPod runs only inside the disposable Job image. The endpoint and
// executable are fixed, independent of the ConfigMap and environment.
func VerifyPod(ctx context.Context, b []byte, id string) ([]byte, error) {
	return verify(ctx, b, id, "/helm", "127.0.0.1:5000")
}

// MatchesResult requires the complete termination message and exact inventory.
func MatchesResult(message, head, id string) bool {
	var r result
	if len(message) > 4096 || json.Unmarshal([]byte(message), &r, json.RejectUnknownMembers(true)) != nil || r.Revision != head || r.InputDigest != id || !maps.Equal(r.Checks, requiredChecks) || len(r.Artifacts) != 3 {
		return false
	}
	seen := map[string]bool{}
	for _, role := range []string{"runtime", "data", "envelope"} {
		a := r.Artifacts[role]
		for _, value := range []string{a.OCI, a.Archive} {
			if !hash.MatchString(value) || seen[value] {
				return false
			}
			seen[value] = true
		}
	}
	return true
}
