package restart

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/fleetiq-deploy/local"
)

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func encoded(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func fixture(t *testing.T) *site {
	root, err := os.MkdirTemp("/var/tmp", "fleetiq-base-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	dir := filepath.Join(root, ".local/instances/test")
	for _, d := range []string{dir, filepath.Join(root, "local/images")} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	var pack [][]byte
	for i, f := range []string{"artifacts.lock.json", "images/backend.Dockerfile", "images/backend.Dockerfile.dockerignore", "images/edge.Dockerfile", "images/edge.Dockerfile.dockerignore", "compose.yaml", "backend-entrypoint.sh", "healthcheck.sh", "Caddyfile"} {
		b, e := local.LocalBase().ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		write(t, filepath.Join(root, "local", f), b)
		if i < 5 {
			pack = append(pack, b)
		}
	}
	write(t, filepath.Join(root, ".local/images.json"), encoded(t, inventory{"sha256:" + strings.Repeat("b", 64), "sha256:" + strings.Repeat("e", 64), sum(bytes.Join(pack, []byte("\n")))}))
	for file, value := range map[string]string{
		"config.json":       `{"httpsPort":58443,"oidc":{"issuer":"https://id.example.org","clientId":"client","authority":"local"}}`,
		"owner.json":        `{"schemaVersion":1,"id":"00000000-0000-4000-8000-000000000001","context":"default","daemonId":"daemon","name":"test"}`,
		"database-password": strings.Repeat("0", 64), "oidc-client-secret": "synthetic-private", "root-ca.crt": "original", "applied-compose.json": `{"name":"fleetiq-dev-test"}`,
	} {
		write(t, filepath.Join(dir, file), []byte(value))
	}
	return &site{root: root, dir: dir, name: "test", home: root, compose: &os.File{}, docker: &os.File{}}
}
func TestBaseRestart(t *testing.T) {
	s := fixture(t)
	p, e := s.load()
	if e != nil {
		t.Fatal(e)
	}
	const project = "fleetiq-dev-test"
	fault := ""
	calls := 0
	canary := "unrelated"
	s.ready = func(_ context.Context, port string, ca []byte) bool {
		return port == "58443" && string(ca) == "original" && fault != "tls"
	}
	ids := []string{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)}
	names := []string{"postgres", "backend", "edge"}
	refs := []string{p.Lock.Images.Postgres, p.Images.Backend, p.Images.Edge}
	images := []string{"sha256:" + strings.Repeat("d", 64), refs[1], refs[2]}
	s.call = func(ctx context.Context, tool *os.File, env []string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		if strings.Contains(cmd, canary) || strings.Contains(cmd+strings.Join(env, " "), "synthetic-private") {
			t.Fatal("out of scope")
		}
		if tool == s.compose {
			switch strings.Join(args[6:], " ") {
			case "config --format json":
				return encoded(t, p.Applied), nil
			case "config --hash *":
				return fmt.Appendf(nil, "postgres %s\nbackend %s\nedge %s", ids[0], ids[1], ids[2]), nil
			case "restart --no-deps postgres backend edge":
				calls++
				if fault == "lost" {
					return nil, io.ErrUnexpectedEOF
				}
				return nil, nil
			}
			t.Fatal(cmd)
		}
		switch cmd {
		case "context show":
			if fault == "late" {
				fault = "context"
				return []byte("default"), nil
			}
			if fault == "context" {
				return []byte("wrong"), nil
			}
			return []byte("default"), nil
		case "context inspect default":
			return []byte(`[{"Endpoints":{"docker":{"Host":"unix:///var/run/docker.sock"}}}]`), nil
		}
		if !strings.HasPrefix(cmd, "--host unix:///var/run/docker.sock ") {
			t.Fatal(cmd)
		}
		args = args[2:]
		if args[0] == "info" {
			if fault == "daemon" {
				return []byte("linux other"), nil
			}
			return []byte("linux daemon"), nil
		}
		if args[0] == "ps" {
			switch args[len(args)-1] {
			case "volume=" + project + "_database":
				return []byte(ids[0]), nil
			case "volume=" + project + "_certificates":
				return []byte(ids[2]), nil
			}
			result := strings.Join(ids, " ")
			if fault == "extra" {
				result += " other"
			}
			return []byte(result), nil
		}
		if args[1] == "ls" {
			first := "application"
			if args[0] == "volume" {
				first = "certificates"
			}
			return []byte(project + "_" + first + " " + project + "_database"), nil
		}
		if args[1] != "inspect" {
			t.Fatal(cmd)
		}
		key := args[2]
		l := labels{prefix + "project": project, "com.fleetiq.deploy.owner": p.Owner.ID}
		if fault == args[0] {
			l["com.fleetiq.deploy.owner"] = "foreign"
		}
		var o object
		switch args[0] {
		case "network", "volume":
			o.Name = key
			o.Labels = l
			l[prefix+args[0]] = strings.TrimPrefix(key, project+"_")
			if args[0] == "network" {
				o.ID = sum([]byte(key))
				o.Internal = key == project+"_database" && fault != "external"
				o.Driver = "bridge"
				peer := ids[2]
				if o.Internal {
					peer = ids[0]
				}
				o.Containers = map[string]struct{}{ids[1]: {}, peer: {}}
			} else {
				o.Driver = "local"
				o.CreatedAt = "original"
				o.Mountpoint = "/volumes/" + key
				if fault == "replaced" {
					o.CreatedAt = "new"
				}
			}
		case "image":
			for i, ref := range refs {
				if key == ref {
					o.ID = images[i]
					if i > 0 {
						src := []source{p.Lock.Sources.Platform, p.Lock.Sources.UX}[i-1]
						o.Config.Labels = labels{"org.opencontainers.image.revision": src.Commit, "org.opencontainers.image.source": src.Repository, "com.fleetiq.deploy.packaging": p.Images.Packaging}
						if fault == "image" {
							o.Config.Labels["com.fleetiq.development"] = "true"
						}
					}
				}
			}
		case "container":
			for i, cid := range ids {
				if cid == key {
					o.ID = cid
					o.Image = images[i]
					o.Config.Image = refs[i]
					o.Config.Labels = l
					l[prefix+"service"] = names[i]
					l[prefix+"config-hash"] = cid
					l[prefix+"oneoff"] = "False"
					if fault == "hash" {
						l[prefix+"config-hash"] = "stale"
					}
					o.State.Running = true
					o.State.Health.Status = "healthy"
					o.State.StartedAt = time.Unix(int64(10+calls), 0).UTC()
					if fault == "partial" && i == 1 {
						o.State.StartedAt = time.Unix(10, 0).UTC()
					}
					o.NetworkSettings.Networks = map[string]struct{ NetworkID string }{}
					for _, network := range [][]string{{"database"}, {"database", "application"}, {"application"}}[i] {
						key := project + "_" + network
						o.NetworkSettings.Networks[key] = struct{ NetworkID string }{sum([]byte(key))}
					}
					bind := func(path, dest string) {
						o.Mounts = append(o.Mounts, mount{Type: "bind", Source: path, Destination: dest})
					}
					vol := func(name, dest string) {
						o.Mounts = append(o.Mounts, mount{Type: "volume", Name: project + "_" + name, Destination: dest, RW: true})
					}
					if i != 2 {
						bind(s.dir+"/database-password", "/run/secrets/database_password")
					}
					switch i {
					case 0:
						vol("database", "/var/lib/postgresql")
						if fault == "mount" {
							o.Mounts[1].Name = "foreign"
						}
					case 1:
						bind(s.dir+"/oidc-client-secret", "/run/secrets/oidc_client_secret")
						for _, f := range []string{"healthcheck.sh", "backend-entrypoint.sh"} {
							bind(s.root+"/local/"+f, "/opt/fleetiq/"+f)
						}
						o.Config.Env = []string{"FLEETIQ_BROWSER_ORIGIN=https://localhost:58443", "FLEETIQ_OIDC_ISSUER=https://id.example.org", "FLEETIQ_OIDC_CLIENT_ID=client", "FLEETIQ_OIDC_IDENTITY_AUTHORITY=local"}
						o.Config.Env = append(o.Config.Env, "FLEETIQ_BIND_ADDRESS=0.0.0.0:8080")
						if fault == "duplicate" {
							o.Config.Env = append(o.Config.Env, "FLEETIQ_OIDC_CLIENT_ID=other")
						}
						if fault == "oidc" {
							o.Config.Env = nil
						}
					case 2:
						if fault == "upstream" {
							o.Config.Env = []string{"FLEETIQ_API_UPSTREAM=other"}
						}
						bind(s.root+"/local/Caddyfile", "/etc/caddy/Caddyfile")
						vol("certificates", "/data")
						o.NetworkSettings.Ports = map[string][]struct{ HostIp, HostPort string }{"8443/tcp": {{"127.0.0.1", "58443"}}}
					}
				}
			}
		default:
			t.Fatal(cmd)
		}
		return encoded(t, []object{o}), nil
	}
	run := func(mode, token string, want bool) string {
		t.Helper()
		h, e := lock.Acquire(t.Context(), lock.Scope{Directory: s.dir})
		if e != nil {
			t.Fatal(e)
		}
		defer h.Close()
		var out bytes.Buffer
		e = operate(t.Context(), h, s, journal, mode, token, &out)
		if (e == nil) != want || !want && out.Len() != 0 {
			t.Fatalf("%s %s: %v %q", mode, fault, e, out.String())
		}
		if !want {
			return ""
		}
		fields := strings.Fields(out.String())
		return fields[len(fields)-1]
	}
	token := run("preview", "", true)
	if _, e := os.Stat(s.dir + "/" + journal); !os.IsNotExist(e) {
		t.Fatal("preview published state")
	}
	for _, bad := range []string{"daemon", "context", "extra", "network", "volume", "container", "image", "mount", "hash", "tls", "oidc", "replaced", "late", "external", "duplicate", "upstream"} {
		fault = bad
		run("--execute", token, false)
		fault = ""
		if run("preview", "", true) != token {
			t.Fatal("restoration", bad)
		}
	}
	write(t, s.dir+"/applied-compose.json", []byte(`{"services":{"alertmanager":{}}}`))
	run("preview", "", false)
	write(t, s.dir+"/applied-compose.json", encoded(t, p.Applied))
	if calls != 0 {
		t.Fatal("early effect")
	}
	fault = "lost"
	run("--execute", token, false)
	fault = "partial"
	run("--recover", token, false)
	fault = "replaced"
	run("--recover", token, false)
	fault = ""
	run("--execute", token, false)
	run("--recover", token, true)
	run("--execute", token, false)
	if calls != 1 {
		t.Fatal("replayed")
	}
	run("--execute", run("preview", "", true), true)
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestPrivateInputs(t *testing.T) {
	s := fixture(t)
	for file, invalid := range map[string][]string{
		"config.json":        {`{"httpsPort":58443,"oidc":{"issuer":"http://id.example.org","clientId":"client","authority":"local"}}`, `{"httpsPort":58443,"oidc":{"issuer":"https://id.example.org","clientId":"client"}}`},
		"oidc-client-secret": {"", "REPLACE_WITH_PROVIDER_CLIENT_SECRET", "first\nsecond"},
		"database-password":  {"wrong"},
		"root-ca.crt":        {""},
	} {
		path := filepath.Join(s.dir, file)
		original, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		for _, value := range invalid {
			write(t, path, []byte(value))
			if _, e := s.load(); e == nil {
				t.Fatal(file)
			}
			write(t, path, original)
			if _, e := s.load(); e != nil {
				t.Fatal(file, e)
			}
		}
	}
}
