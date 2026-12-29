package restart

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stanimirivanov/deployment-primitives/bounded"
	"github.com/stanimirivanov/deployment-primitives/process"
	"github.com/stanimirivanov/fleetiq-deploy/local"
)

const composeSHA = "db1889184726840f75c4f9c001048430d4f25b3be3cb084d3ddd762bc0aed576"

type site struct {
	history
	startupEvidence       *appliedBase
	overlayScope          *overlayInspection
	archive               *archiveInspection
	root, dir, name, home string
	docker, compose       *os.File
	call                  func(context.Context, *os.File, []string, ...string) ([]byte, error)
	ready                 func(context.Context, string, []byte) bool
	env                   []string
}

func openDocker(root, dir, name string) (*site, error) {
	for _, key := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_TLS_VERIFY", "COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "COMPOSE_PROFILES", "COMPOSE_ENV_FILES"} {
		if os.Getenv(key) != "" {
			return nil, refused
		}
	}
	home, e := os.UserHomeDir()
	if e != nil || !filepath.IsAbs(home) {
		return nil, refused
	}
	s := &site{root: root, dir: dir, name: name, home: home, ready: healthy}
	s.call = s.run
	s.docker, e = os.Open("/usr/bin/docker")
	if e != nil {
		return nil, refused
	}
	return s, nil
}

func openSite(root, dir, name string) (*site, error) {
	s, e := openDocker(root, dir, name)
	if e != nil {
		return nil, e
	}
	s.compose, e = os.Open(filepath.Join(s.home, ".docker/cli-plugins/docker-compose"))
	if e != nil {
		s.docker.Close()
		return nil, refused
	}
	raw, e := bounded.Read(s.compose, 64<<20)
	if e != nil || sum(raw) != composeSHA {
		s.close()
		return nil, refused
	}
	return s, nil
}

func (s *site) close() { s.compose.Close(); s.docker.Close() }
func (s *site) run(ctx context.Context, exe *os.File, env []string, args ...string) ([]byte, error) {
	spec := process.Spec{Executable: exe, MaxStdout: 4 << 20, MaxStderr: 1 << 20, Timeout: 15 * time.Second, Cleanup: 2 * time.Second}
	if exe == s.compose && len(args) > 6 && (args[6] == "restart" || args[6] == "down" || args[6] == "run") {
		spec.Timeout = 2 * time.Minute
	}
	if exe == s.compose && ((len(args) > 6 && args[6] == "up") || (len(args) > 8 && args[8] == "up")) {
		spec.Timeout = 4 * time.Minute
	}
	if exe == s.docker && len(args) > 2 && args[2] == "stop" {
		spec.Timeout = 2 * time.Minute
	}
	argv := append([]string{exe.Name()}, args...)
	result, e := process.Run(ctx, spec.WithInvocation(argv, s.root, append([]string{"HOME=" + s.home, "PATH=/usr/bin:/bin", "COMPOSE_DISABLE_ENV_FILE=1"}, env...), nil))
	return result.Stdout(), e
}

func (s *site) base(ctx context.Context, args ...string) ([]byte, error) {
	return s.call(ctx, s.compose, s.env, append([]string{"--project-name", "fleetiq-dev-" + s.name, "--project-directory", filepath.Join(s.root, "local"), "--file", filepath.Join(s.root, "local/compose.yaml")}, args...)...)
}

func (s *site) restart(ctx context.Context) error {
	_, e := s.base(ctx, "restart", "--no-deps", "postgres", "backend", "edge")
	return e
}

type owner struct {
	Schema  int    `json:"schemaVersion"`
	Name    string `json:"name"`
	ID      string `json:"id"`
	Context string `json:"context"`
	Daemon  string `json:"daemonId"`
}

type config struct {
	Port int `json:"httpsPort"`
	OIDC struct {
		Issuer    string `json:"issuer"`
		Client    string `json:"clientId"`
		Authority string `json:"authority"`
	} `json:"oidc"`
}

type inventory struct {
	Backend   string `json:"backend"`
	Edge      string `json:"edge"`
	Packaging string `json:"packaging"`
}

type source struct{ Repository, Commit string }
type selection struct {
	Owner  owner
	Config config
	Images inventory
	Lock   struct {
		Sources struct{ Platform, UX source }
		Images  struct{ Postgres string }
	}
	Applied any
	CA      []byte
	Files   string
}

var id = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,128}$")
var uuid = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")
var imageID = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

func read(path string) ([]byte, string) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return nil, ""
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ""
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0002 != 0 {
		return nil, ""
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		return nil, ""
	}
	b, e := bounded.Read(f, 2<<20)
	if e != nil {
		return nil, ""
	}
	return b, fmt.Sprintf("%d/%d/%v;", st.Dev, st.Ino, st.Ctim)
}

func (s *site) reviewed(path string) ([]byte, error) {
	expected, e := local.LocalBase().ReadFile(path)
	actual, _ := read(filepath.Join(s.root, "local", path))
	if e != nil || !bytes.Equal(expected, actual) {
		return nil, refused
	}
	return expected, nil
}

func (s *site) packaging(dst any) (string, error) {
	var files [][]byte
	for _, path := range []string{"artifacts.lock.json", "images/backend.Dockerfile", "images/backend.Dockerfile.dockerignore", "images/edge.Dockerfile", "images/edge.Dockerfile.dockerignore"} {
		b, e := s.reviewed(path)
		if e != nil {
			return "", e
		}
		files = append(files, b)
	}
	if !decode(files[0], dst) {
		return "", refused
	}
	return sum(bytes.Join(files, []byte("\n"))), nil
}

func (s *site) load() (selection, error) {
	p, e := s.inputs()
	if e != nil {
		return p, e
	}
	raw, _ := read(filepath.Join(s.dir, s.file(recipe)))
	if json.Unmarshal(raw, &p.Applied) != nil || p.Applied == nil {
		return p, refused
	}
	p.CA, _ = read(filepath.Join(s.dir, "root-ca.crt"))
	if len(p.CA) == 0 {
		return p, refused
	}
	return p, nil
}

func (s *site) inputs() (selection, error) {
	var p selection
	packaging, e := s.packaging(&p.Lock)
	if e != nil {
		return p, e
	}
	for _, path := range []string{"compose.yaml", "backend-entrypoint.sh", "healthcheck.sh", "Caddyfile"} {
		if _, e := s.reviewed(path); e != nil {
			return p, e
		}
	}
	for path, dst := range map[string]any{"owner.json": &p.Owner, "config.json": &p.Config, "../../images.json": &p.Images} {
		raw, _ := read(filepath.Join(s.dir, path))
		if json.Unmarshal(raw, dst, json.RejectUnknownMembers(true)) != nil {
			return p, refused
		}
	}
	o, c, im := p.Owner, p.Config, p.Images
	if o.Schema != 1 ||
		o.Name != s.name ||
		!uuid.MatchString(o.ID) ||
		!id.MatchString(o.Context) ||
		strings.HasPrefix(o.Context, "-") ||
		o.Daemon == "" ||
		im.Packaging != packaging ||
		!imageID.MatchString(im.Backend) ||
		!imageID.MatchString(im.Edge) {
		return p, refused
	}
	u, e := url.Parse(c.OIDC.Issuer)
	if e != nil ||
		u.Scheme != "https" ||
		u.Hostname() == "" ||
		!validIssuerPort(u) ||
		u.User != nil ||
		strings.ContainsAny(c.OIDC.Issuer, "?#\r\n") ||
		strings.Contains(strings.ToLower(u.Hostname()), ".invalid") ||
		!id.MatchString(c.OIDC.Client) ||
		!id.MatchString(c.OIDC.Authority) ||
		c.Port < 1024 ||
		c.Port > 65535 {
		return p, refused
	}
	db, a := read(filepath.Join(s.dir, "database-password"))
	secret, b := read(filepath.Join(s.dir, "oidc-client-secret"))
	secret = bytes.TrimSuffix(bytes.TrimSuffix(secret, []byte("\n")), []byte("\r"))
	if !digest.Match(db) || len(bytes.TrimSpace(secret)) == 0 || len(secret) > 4096 || bytes.ContainsAny(secret, "\x00\r\n") || bytes.HasPrefix(secret, []byte("REPLACE_")) {
		return p, refused
	}
	p.Files = a + b
	return p, nil
}

func validIssuerPort(u *url.URL) bool {
	if u.Port() == "" {
		return !strings.HasSuffix(u.Host, ":")
	}
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	return e == nil && port > 0
}

func publicCA(ca []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(ca)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || !bytes.Equal(ca, pem.EncodeToMemory(block)) {
		return nil, refused
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil || !cert.IsCA || !bytes.Equal(cert.RawIssuer, cert.RawSubject) || cert.CheckSignatureFrom(cert) != nil {
		return nil, refused
	}
	return cert, nil
}

func healthy(ctx context.Context, port string, ca []byte) bool {
	cert, e := publicCA(ca)
	if e != nil {
		return false
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", "127.0.0.1:"+port)
	}}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", "https://localhost:"+port+"/health/ready", nil)
	if e != nil {
		return false
	}
	res, e := transport.RoundTrip(req)
	if e != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 204
}

func (s *site) render(ctx context.Context, p selection, host string) (map[string]string, error) {
	model, e := s.model(ctx, p, host)
	if e != nil || !reflect.DeepEqual(model, p.Applied) {
		return nil, refused
	}
	return s.hashes(ctx)
}

func (s *site) model(ctx context.Context, p selection, host string) (any, error) {
	c := p.Config
	port := fmt.Sprint(c.Port)
	s.env = []string{
		"DOCKER_HOST=" + host,
		"FLEETIQ_OWNER=" + p.Owner.ID,
		"FLEETIQ_HTTPS_PORT=" + port,
		"FLEETIQ_POSTGRES_IMAGE=" + p.Lock.Images.Postgres,
		"FLEETIQ_BACKEND_IMAGE=" + p.Images.Backend,
		"FLEETIQ_EDGE_IMAGE=" + p.Images.Edge,
		"FLEETIQ_DATABASE_PASSWORD_FILE=" + filepath.Join(s.dir, "database-password"),
		"FLEETIQ_OIDC_SECRET_FILE=" + filepath.Join(s.dir, "oidc-client-secret"),
		"FLEETIQ_BROWSER_ORIGIN=https://localhost:" + port,
		"FLEETIQ_OIDC_ISSUER=" + c.OIDC.Issuer,
		"FLEETIQ_OIDC_CLIENT_ID=" + c.OIDC.Client,
		"FLEETIQ_OIDC_IDENTITY_AUTHORITY=" + c.OIDC.Authority,
	}
	raw, e := s.base(ctx, "config", "--format", "json")
	var model any
	if e != nil || json.Unmarshal(raw, &model) != nil || model == nil {
		return nil, refused
	}
	return model, nil
}

func (s *site) hashes(ctx context.Context) (map[string]string, error) {
	raw, e := s.base(ctx, "config", "--hash", "*")
	fields := strings.Fields(string(raw))
	if e != nil || len(fields) != 6 {
		return nil, refused
	}
	hashes := map[string]string{}
	for i := 0; i < 6; i += 2 {
		if !digest.MatchString(fields[i+1]) {
			return nil, refused
		}
		hashes[fields[i]] = fields[i+1]
	}
	return hashes, nil
}
