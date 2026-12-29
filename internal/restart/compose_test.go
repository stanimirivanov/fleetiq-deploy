//go:build composeoffline

package restart

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Exercise the actual pinned standalone executable without any engine or context.
func TestPinnedRender(t *testing.T) {
	f := fixture(t)
	home := f.root
	plugin := filepath.Join(home, ".docker/cli-plugins/docker-compose")
	if e := os.MkdirAll(filepath.Dir(plugin), 0700); e != nil {
		t.Fatal(e)
	}
	write(t, plugin, []byte("substituted"))
	t.Setenv("HOME", home)
	if _, e := openSite(f.root, f.dir, f.name); e == nil {
		t.Fatal("unreviewed plugin")
	}
	if e := os.Remove(plugin); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(os.Getenv("FLEETIQ_TEST_COMPOSE"), plugin); e != nil {
		t.Fatal(e)
	}
	s, e := openSite(f.root, f.dir, f.name)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	p, e := s.load()
	if e != nil {
		t.Fatal(e)
	}
	host := "unix://" + home + "/absent.sock"
	s.call = func(ctx context.Context, exe *os.File, env []string, args ...string) ([]byte, error) {
		if exe != s.compose || (args[6] != "config" && (args[6] != "--file" || args[len(args)-3] != "config")) {
			t.Fatal("unexpected operation")
		}
		b, e := s.run(ctx, exe, env, args...)
		if e != nil {
			t.Fatal(e)
		}
		if args[7] == "--format" {
			write(t, s.dir+"/applied-compose.json", b)
		}
		return b, nil
	}
	if _, e := s.render(t.Context(), p, host); e == nil {
		t.Fatal("stale applied model")
	}
	p, e = s.load()
	if e != nil {
		t.Fatal(e)
	}
	hashes, e := s.render(t.Context(), p, host)
	if e != nil || len(hashes) != 3 {
		t.Fatal(e)
	}
	if e := os.Mkdir(f.root+"/local/analytics", 0700); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile("../../local/analytics/compose.yaml")
	if e != nil {
		t.Fatal(e)
	}
	write(t, f.root+"/local/analytics/compose.yaml", data)
	var lock struct{ Images struct{ Alertmanager string } }
	if _, e := s.packaging(&lock); e != nil {
		t.Fatal(e)
	}
	s.routerEnv(lock.Images.Alertmanager)
	if e := os.Mkdir(f.root+"/local/archive", 0700); e != nil {
		t.Fatal(e)
	}
	archive, err := os.ReadFile("../../local/archive/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.root+"/local/archive/compose.yaml", archive)
	s.env = append(s.env, "FLEETIQ_ARCHIVE_ENDPOINT=https://storage.example/", "FLEETIQ_ARCHIVE_TENANT_ID=a", "FLEETIQ_ARCHIVE_REGION=eu", "FLEETIQ_ARCHIVE_BUCKET=archive", "FLEETIQ_ARCHIVE_ACCESS_KEY_FILE="+s.dir+"/archive-access-key", "FLEETIQ_ARCHIVE_SECRET_KEY_FILE="+s.dir+"/archive-secret-key")
	s.archive = &archiveInspection{}
	if err = s.archiveHashes(t.Context(), hashes); err != nil {
		t.Fatal(err)
	}
	s.archive = nil
	analytics, e := s.overlayHashes(t.Context(), analyticsGroup)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(f.root+"/local/pipeline", 0700); e != nil {
		t.Fatal(e)
	}
	data, e = os.ReadFile("../../local/pipeline/compose.yaml")
	if e != nil {
		t.Fatal(e)
	}
	write(t, f.root+"/local/pipeline/compose.yaml", data)
	s.env = append(s.env, "FLEETIQ_TCP_PORT=55027", "FLEETIQ_TCP_IDENTITY_POLICY=registered-identifiers", "FLEETIQ_TCP_TENANT_ID=a", "FLEETIQ_TCP_CHANNEL_ID=b", "FLEETIQ_TCP_PACKAGE_ID=c", "FLEETIQ_TCP_PACKAGE_VERSION=1")
	pipeline, e := s.overlayHashes(t.Context(), pipelineGroup)
	if e != nil {
		t.Fatal(e)
	}
	both, e := s.overlayHashes(t.Context(), combinedGroup)
	if e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(both, slices.Concat(analytics, pipeline)) {
		t.Fatal("combined hashes differ from the ordered standalone service hashes")
	}
	t.Run("demo", func(t *testing.T) { pinnedDemo(t, s) })
}

func pinnedDemo(t *testing.T, s *site) {
	if err := os.Mkdir(s.root+"/local/demo", 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../local/demo/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.root+"/local/demo/compose.yaml", data)
	const image = "ghcr.io/stanimirivanov/fleetiq-simulator@sha256:bdb77b9c6e63ea282c0f3cd8fa37213c71f7413fcda37726ea3501ee73a9b977"
	files := demoFiles{demo: data}

	files.base, err = os.ReadFile("../../local/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files.pipeline, err = os.ReadFile("../../local/pipeline/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.verifyDemoModel(t.Context(), files, strings.Replace(image, "bdb7", "aaaa", 1)); err == nil {
		t.Fatal("different simulator accepted")
	}
	if err = s.verifyDemoModel(t.Context(), files, image); err != nil {
		t.Fatal(err)
	}
	for i, entry := range s.env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "FLEETIQ_HTTPS_PORT":
			s.env[i] = key + "=58443"
		case "FLEETIQ_BROWSER_ORIGIN":
			s.env[i] = key + "=" + demoBrowser
		case "FLEETIQ_OIDC_ISSUER":
			s.env[i] = key + "=" + demoIssuer
		}
	}
	s.env = append(s.env, "FLEETIQ_SIMULATOR_IMAGE="+image, "FLEETIQ_DEMO_USER=1000:1000",
		"FLEETIQ_DEMO_ISSUER_DIR="+s.dir+"/demo-issuer", "FLEETIQ_DEMO_INPUT_DIR="+s.dir+"/demo-inputs",
		"FLEETIQ_DEMO_CADDY_FILE="+s.dir+"/demo-public/Caddyfile", "FLEETIQ_DEMO_CA_FILE="+s.dir+"/demo-public/ca.crt",
		"FLEETIQ_DEMO_CERT_FILE="+s.dir+"/demo-public/tls.crt", "FLEETIQ_DEMO_KEY_FILE="+s.dir+"/demo-public/tls.key")
	raw, err := s.base(t.Context(), "--file", s.root+"/local/pipeline/compose.yaml", "--file", s.root+"/local/demo/compose.yaml",
		"--profile", "demo-send", "config", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var model struct {
		Services map[string]struct {
			Image string
			Pull  string `json:"pull_policy"`
			Ports []struct {
				Host      string `json:"host_ip"`
				Published string
			}
		}
	}
	if !decode(raw, &model) {
		t.Fatal("invalid Compose model")
	}
	if len(model.Services) != 9 {
		t.Fatal("unexpected demo service count")
	}
	for _, name := range []string{"postgres", "backend", "edge", "replay-worker", "semantic-worker", "projection-worker", "tcp-ingestion", "demo-issuer", "simulator"} {
		service, ok := model.Services[name]
		if !ok {
			t.Fatalf("missing %s", name)
		}
		if (name == "simulator" || name == "demo-issuer") && (service.Image != image || service.Pull != "never") {
			t.Fatalf("unexpected runtime for %s", name)
		}
		port := map[string]string{"edge": "58443", "demo-issuer": "59443"}[name]
		if port == "" {
			if len(service.Ports) != 0 {
				t.Fatalf("published %s", name)
			}
		} else if len(service.Ports) != 1 || service.Ports[0].Host != "127.0.0.1" || service.Ports[0].Published != port {
			t.Fatalf("unexpected publication for %s", name)
		}
	}
}
