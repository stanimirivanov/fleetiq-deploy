//go:build composeoffline

package restart

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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
}
