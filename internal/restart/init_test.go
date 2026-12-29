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
	root, e := os.MkdirTemp("/var/tmp", "init-")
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
	fault := ""
	calls := 0
	s.call = func(ctx context.Context, _ *os.File, _ []string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "context show":
			return []byte("default"), nil
		case "context inspect default":
			return []byte(`[{"Endpoints":{"docker":{"Host":"unix:///fake.sock"}}}]`), nil
		case "--host unix:///fake.sock info --format {{.OSType}} {{.ID}}":
			calls++
			if calls == 2 && fault == "stage" {
				paths, e := filepath.Glob(root + "/.local/instances/.init-*/owner.json")
				if e != nil || len(paths) != 1 {
					t.Fatal("missing stage")
				}
				write(t, paths[0], []byte("changed"))
			}
			return []byte(daemon), nil
		}
		if len(args) > 3 && args[3] == "ls" {
			switch fault {
			case "error":
				return nil, refused
			case "label":
				if args[len(args)-1] == "--quiet" {
					return []byte("foreign"), nil
				}
			case "volume":
				if args[2] == "volume" && args[len(args)-1] == "{{.Name}}" {
					return []byte("fleetiq-dev-test_database"), nil
				}
			}
			return nil, nil
		}
		t.Fatalf("unexpected %v", args)
		return nil, refused
	}
	var out bytes.Buffer
	run := func(mode, token string) error {
		calls = 0
		out.Reset()
		return s.initialize(t.Context(), mode, token, &out)
	}
	if e := run("preview", ""); e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(out.String())
	token := fields[len(fields)-1]
	if _, e := os.Lstat(root + "/.local"); !os.IsNotExist(e) {
		t.Fatal("preview wrote state")
	}
	for _, fault = range []string{"error", "volume", "label", "stage"} {
		if run("--execute", token) == nil {
			t.Fatalf("accepted %s", fault)
		}
		if _, e := os.Lstat(dir); !os.IsNotExist(e) {
			t.Fatal("published partial state")
		}
	}
	fault = ""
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
	for name, mode := range map[string]os.FileMode{"": 0700, "owner.json": 0600, "config.json": 0600, "database-password": 0644, "oidc-client-secret": 0644, "init-state.json": 0600} {
		info, e := os.Stat(filepath.Join(dir, name))
		if e != nil || info.Mode().Perm() != mode {
			t.Fatal("mode", name)
		}
	}
	var o owner
	raw, _ := read(dir + "/owner.json")
	if !decode(raw, &o) || o.Name != "test" || o.Schema != 1 || o.Context != "default" || o.Daemon != "daemon" || !uuid.MatchString(o.ID) {
		t.Fatal("owner")
	}
	write(t, dir+"/config.json", []byte("{}"))
	if run("--recover", token) == nil {
		t.Fatal("adopted changed files")
	}
}
