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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testEdge struct {
	port, fingerprint string
	ca                []byte
	unhealthy         atomic.Bool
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
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}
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
	run(0, "trust", "--execute", plan)
	if data, e := os.ReadFile(path); e != nil || !bytes.Equal(data, edge.ca) {
		t.Fatal("wrong CA")
	}
	run(0, "trust", "--recover", plan)
	run(0, "restart", "--execute", token(run(0, "restart")))
}
