package cli_test

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testEdge struct {
	port, fingerprint string
	ca                []byte
	unhealthy         atomic.Bool
	certificate       atomic.Pointer[tls.Certificate]
}

func newEdge(t *testing.T) *testEdge {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, DNSNames: []string{"localhost"}}
	raw, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if e != nil {
		t.Fatal(e)
	}
	edge := &testEdge{fingerprint: fmt.Sprintf("%x", sha256.Sum256(raw)), ca: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/health/ready" || r.TLS.ServerName != "localhost" {
			t.Error("wrong request")
		}
		if edge.unhealthy.Load() {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	leaf := *tmpl
	leaf.IsCA = false
	leaf.KeyUsage = x509.KeyUsageDigitalSignature
	leaf.SerialNumber = big.NewInt(2)
	leafPub, leafKey, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signed, e := x509.CreateCertificate(rand.Reader, &leaf, tmpl, leafPub, key)
	if e != nil {
		t.Fatal(e)
	}
	edge.certificate.Store(&tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: leafKey})
	server.TLS = &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return edge.certificate.Load(), nil }}
	server.StartTLS()
	t.Cleanup(server.Close)
	edge.port = strings.TrimPrefix(server.URL, "https://127.0.0.1:")
	return edge
}

func archiveCA(t *testing.T, data []byte) []byte {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	if e := tw.WriteHeader(&tar.Header{Name: "root.crt", Mode: 0600, Size: int64(len(data))}); e != nil {
		t.Fatal(e)
	}
	if _, e := tw.Write(data); e != nil {
		t.Fatal(e)
	}
	if e := tw.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

func installedTrust(t *testing.T, edge *testEdge, root, bin string, run func(int, string, ...string) string) {
	path := root + "/.local/instances/fresh/root-ca.crt"
	if e := os.WriteFile(root+"/public.tar", archiveCA(t, edge.ca), 0600); e != nil {
		t.Fatal(e)
	}
	preview := run(0, "trust")
	if !strings.Contains(preview, edge.fingerprint) {
		t.Fatal(preview)
	}
	token := func(output string) string { f := strings.Fields(output); return f[len(f)-1] }
	plan := token(preview)
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("preview published CA")
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	write := func(name string, b []byte) { must(os.WriteFile(name, b, 0600)) }
	run(1, "trust", "--recover", plan)
	for _, fault := range []string{"changed", "foreign", "consumer", "endpoint", "replaced", "restarted", ".local/instances/fresh/restart-state.json"} {
		write(root+"/"+fault, nil)
		run(1, "trust", "--execute", plan)
		must(os.Remove(root + "/" + fault))
	}
	for _, file := range []string{"up-result", "applied-compose.json"} {
		name := filepath.Join(filepath.Dir(path), file)
		orig, e := os.ReadFile(name)
		must(e)
		write(name, bytes.Repeat([]byte("a"), len(orig)))
		run(1, "trust", "--execute", plan)
		write(name, orig)
	}
	valid := archiveCA(t, edge.ca)
	other := newEdge(t)
	rotated := archiveCA(t, other.ca)
	for _, bad := range [][]byte{
		valid[:len(valid)-512],
		append(bytes.Clone(valid[:len(valid)-1024]), valid...),
		archiveCA(t, append([]byte("synthetic-private\n"), edge.ca...)),
		archiveCA(t, bytes.Repeat(edge.ca, 2)),
		rotated,
	} {
		write(root+"/public.tar", bad)
		run(1, "trust")
	}
	original := edge.certificate.Swap(other.certificate.Load())
	if token(run(0, "trust")) == plan {
		t.Fatal("rotation did not invalidate preview")
	}
	run(1, "trust", "--execute", plan)
	edge.certificate.Store(original)
	write(root+"/public.tar", valid)
	edge.unhealthy.Store(true)
	run(1, "trust", "--execute", plan)
	edge.unhealthy.Store(false)
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("published on refusal")
	}
	write(path, []byte("canary"))
	run(1, "trust", "--execute", plan)
	run(1, "trust", "--recover", plan)
	if data, e := os.ReadFile(path); e != nil || string(data) != "canary" {
		t.Fatal("overwritten destination")
	}
	must(os.Remove(path))
	if run(0, "trust") != preview {
		t.Fatal("preview not restored")
	}

	// Lose the final reply after the single create-once write.
	r, w, e := os.Pipe()
	must(e)
	must(r.Close())
	cmd := exec.Command(bin, "local", "trust", "fresh", "--execute", plan)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + filepath.Dir(root), "PATH=/missing"}
	cmd.Stdout = w
	if cmd.Run() == nil {
		t.Fatal("expected lost reply")
	}
	must(w.Close())
	before, e := os.Stat(path)
	must(e)
	run(1, "trust", "--execute", plan)
	run(1, "trust", "--recover", strings.Repeat("a", 64))
	if !strings.Contains(run(0, "trust", "--recover", plan), edge.fingerprint) {
		t.Fatal("missing observed fingerprint")
	}
	installedRestart(t, edge, root, run)
	after, e := os.Stat(path)
	must(e)
	if data, e := os.ReadFile(path); e != nil || !bytes.Equal(data, edge.ca) || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("changed CA")
	}
	run(1, "trust", "--recover", plan)
}

func installedRestart(t *testing.T, edge *testEdge, root string, run func(int, string, ...string) string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	preview := func() string {
		fields := strings.Fields(run(0, "restart"))
		return fields[len(fields)-1]
	}
	legacyRestart(t, root, run, preview)
	plan := preview()
	faults := []string{"endpoint", "consumer", "missing", "replaced", "alternate"}
	for _, fault := range faults {
		must(os.WriteFile(root+"/"+fault, nil, 0600))
		run(1, "restart")
		run(1, "restart", "--execute", plan)
		must(os.Remove(root + "/" + fault))
	}
	dir := root + "/.local/instances/fresh/"
	for _, file := range []string{"up-applied.json", "up-intent", "up-result", "init-state.json"} {
		must(os.Rename(dir+file, root+"/saved"))
		run(1, "restart")
		run(1, "restart", "--execute", plan)
		must(os.Rename(root+"/saved", dir+file))
	}
	edge.unhealthy.Store(true)
	run(1, "restart", "--execute", plan)
	edge.unhealthy.Store(false)
	for _, name := range []string{root + "/restarted", dir + "restart-state.json"} {
		if _, e := os.Lstat(name); !os.IsNotExist(e) {
			t.Fatal("unexpected restart effect", name)
		}
	}
	if preview() != plan {
		t.Fatal("restart approval not restored")
	}
	must(os.WriteFile(root+"/lost", nil, 0600))
	run(1, "restart", "--execute", plan)
	must(os.Remove(root + "/lost"))
	run(1, "restart", "--execute", plan)
	for _, fault := range faults {
		must(os.WriteFile(root+"/"+fault, nil, 0600))
		run(1, "restart", "--recover", plan)
		must(os.Remove(root + "/" + fault))
	}
	edge.unhealthy.Store(true)
	run(1, "restart", "--recover", plan)
	edge.unhealthy.Store(false)
	run(0, "restart", "--recover", plan)
	run(1, "restart", "--execute", plan)
	run(0, "restart", "--execute", preview())
	if calls, e := os.ReadFile(root + "/restarted"); e != nil || string(calls) != "rr" {
		t.Fatal("expected exactly two restarts")
	}
}
