package restart

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/local"
)

func TestInitialize(t *testing.T) {
	root, e := os.MkdirTemp("/tmp", "init-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(root); e != nil {
			t.Error(e)
		}
	})
	if e := os.Mkdir(root+"/local", 0700); e != nil {
		t.Fatal(e)
	}
	template, e := local.LocalBase().ReadFile("config.example.json")
	if e != nil {
		t.Fatal(e)
	}
	write(t, root+"/local/config.example.json", template)
	dir := filepath.Join(root, ".local/instances/test")
	s := &site{root: root, name: "test", dir: dir}
	daemon := "linux daemon"
	s.call = func(ctx context.Context, _ *os.File, _ []string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "context show":
			return []byte("default"), nil
		case "context inspect default":
			return []byte(`[{"Endpoints":{"docker":{"Host":"unix:///fake.sock"}}}]`), nil
		case "--host unix:///fake.sock info --format {{.OSType}} {{.ID}}":
			return []byte(daemon), nil
		}
		if len(args) > 3 && args[3] == "ls" {
			return nil, nil
		}
		t.Fatalf("unexpected %v", args)
		return nil, refused
	}
	var out bytes.Buffer
	run := func(mode, token string) error { out.Reset(); return s.initialize(t.Context(), mode, token, &out) }
	if e := run("preview", ""); e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(out.String())
	token := fields[len(fields)-1]
	if _, e := os.Lstat(root + "/.local"); !os.IsNotExist(e) {
		t.Fatal("preview wrote state")
	}
	daemon = "linux other"
	if run("--execute", token) == nil {
		t.Fatal("changed daemon")
	}
	daemon = "linux daemon"
	if e := run("--execute", token); e != nil {
		t.Fatal(e)
	}
	db, _ := read(dir + "/database-password")
	if !digest.Match(db) || bytes.Contains(out.Bytes(), db) {
		t.Fatal("password")
	}
	if run("--execute", token) == nil || run("--recover", token) != nil {
		t.Fatal("repeat or recovery")
	}
}
