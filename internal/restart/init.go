package restart

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/stanimirivanov/deployment-primitives/durable"
	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/fleetiq-deploy/local"
	"golang.org/x/sys/unix"
)

var initRefused = errors.New("init refused; check checkout, private paths, pinned Compose, empty project and original Docker target")
var initUncertain = errors.New("init interrupted; preserve private state and check --recover with the original digest before retrying")

const initReceipt = "init-state.json"

func directoryID(path string) (string, error) {
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return "", initRefused
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(os.Geteuid()) {
		return "", initRefused
	}
	return fmt.Sprintf("%d/%d", st.Dev, st.Ino), nil
}

func syncPath(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// Require controlled parents even when resuming after a crash during mkdir.
func (s *site) parents(create bool) error {
	parent := s.root
	for _, leaf := range []string{".local", "instances"} {
		path := filepath.Join(parent, leaf)
		if create {
			if e := os.Mkdir(path, 0700); e != nil && !errors.Is(e, os.ErrExist) {
				return initRefused
			}
			if syncPath(parent) != nil {
				return initRefused
			}
		} else if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if _, e := directoryID(path); e != nil {
			return e
		}
		parent = path
	}
	return nil
}

// Check both labelled leftovers and collisions without Compose labels.
// A failed inventory is never equivalent to an empty one.
func (s *site) emptyProject(ctx context.Context, host string) bool {
	return s.freeNames(ctx, host, false)
}
func (s *site) freeNames(ctx context.Context, host string, retained bool) bool {
	project := "fleetiq-dev-" + s.name
	for _, kind := range []string{"container", "network", "volume"} {
		args := []string{"--host", host, kind, "ls"}
		format := "{{.Name}}"
		if kind == "container" {
			args = append(args, "--all")
			format = "{{.Names}}"
		}
		if !retained {
			b, e := s.call(ctx, s.docker, nil, append(args, "--filter", "label="+prefix+"project="+project, "--quiet")...)
			if e != nil || len(bytes.TrimSpace(b)) != 0 {
				return false
			}
		}
		b, e := s.call(ctx, s.docker, nil, append(args, "--format", format)...)
		if e != nil {
			return false
		}
		for _, name := range strings.Fields(string(b)) {
			if retained && kind == "volume" && (name == project+"_database" || name == project+"_certificates") {
				continue
			}
			if name == project || strings.HasPrefix(name, project+"_") || strings.HasPrefix(name, project+"-") {
				return false
			}
		}
	}
	return true
}

func (s *site) initPlan(ctx context.Context, template []byte) (dockerIdentity, string, error) {
	root, e := directoryID(s.root)
	raw, _ := read(filepath.Join(s.root, "local/config.example.json"))
	if e != nil || len(template) == 0 || !bytes.Equal(raw, template) || s.parents(false) != nil {
		return dockerIdentity{}, "", initRefused
	}
	d, e := s.dockerTarget(ctx, "")
	if e != nil || !s.emptyProject(ctx, d.Host) || ctx.Err() != nil {
		return d, "", initRefused
	}
	return s.initIdentity(d, root, template)
}

func (s *site) initIdentity(d dockerIdentity, root string, template []byte) (dockerIdentity, string, error) {
	b, e := json.Marshal([]any{"init-v1", s.dir, root, d, sum(template), composeSHA})
	return d, sum(b), e
}

func (s *site) initialize(ctx context.Context, mode, token string, out io.Writer) error {
	root, e := lock.Acquire(ctx, lock.Scope{Directory: s.root})
	if e != nil {
		return initRefused
	}
	defer root.Close()
	template, e := local.LocalBase().ReadFile("config.example.json")
	if e != nil {
		return initRefused
	}
	d, plan, e := s.initPlan(ctx, template)
	if e != nil || mode != "preview" && token != plan {
		return initRefused
	}
	if mode == "--recover" {
		if s.recoverInit(ctx, plan) != nil {
			return initRefused
		}
	} else {
		if _, e := os.Lstat(s.dir); !errors.Is(e, os.ErrNotExist) {
			return initRefused
		}
		if mode == "preview" {
			_, e = fmt.Fprintf(out, "preview init %q project fleetiq-dev-%s context %s host %q daemon %s create private owner, example config, random database password and OIDC placeholder --execute %s\n", s.dir, s.name, d.Context, d.Host, sum([]byte(d.Daemon)), plan)
			return e
		}
		if mode != "--execute" || s.parents(true) != nil {
			return initRefused
		}
		if e := s.publish(ctx, d, template, plan); e != nil {
			return e
		}
	}
	_, e = fmt.Fprintf(out, "observed initialized instance %s; configure OIDC before startup\n", s.name)
	return e
}

func (s *site) publish(ctx context.Context, d dockerIdentity, template []byte, plan string) error {
	parent := filepath.Dir(s.dir)
	stage, e := os.MkdirTemp(parent, ".init-")
	if e != nil {
		return initRefused
	}
	// Keep the lock on this inode across publication. Never adopt an orphan.
	h, e := lock.Acquire(ctx, lock.Scope{Directory: stage})
	if e != nil {
		return initUncertain
	}
	defer h.Close()
	var u [16]byte
	var password [32]byte
	rand.Read(u[:])
	rand.Read(password[:])
	u[6] = u[6]&15 | 64
	u[8] = u[8]&63 | 128
	uid := fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:])
	b, e := json.Marshal(owner{1, s.name, uid, d.Context, d.Daemon})
	if e != nil {
		return initUncertain
	}
	files := map[string][]byte{
		"owner.json":         b,
		"config.json":        template,
		"database-password":  fmt.Appendf(nil, "%x", password),
		"oidc-client-secret": []byte("REPLACE_WITH_PROVIDER_CLIENT_SECRET"),
	}
	for name, data := range files {
		if durable.CreateOnce(h, name, data) != nil {
			return initUncertain
		}
		// Compose bind mounts must be readable by the container UID.
		if name == "database-password" || name == "oidc-client-secret" {
			path := filepath.Join(stage, name)
			if os.Chmod(path, 0644) != nil || syncPath(path) != nil {
				return initUncertain
			}
		}
	}
	receipt, e := initProof(stage, plan)
	if e != nil || durable.CreateOnce(h, initReceipt, receipt) != nil {
		return initUncertain
	}
	_, again, e := s.initPlan(ctx, template)
	if e != nil || again != plan || !intact(h, stage, plan) || ctx.Err() != nil {
		return initUncertain
	}
	if unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, s.dir, unix.RENAME_NOREPLACE) != nil || syncPath(parent) != nil {
		return initUncertain
	}
	return nil
}

// Only the private receipt carries a fingerprint of the original file set.
func initProof(dir, plan string) ([]byte, error) {
	original, e := fileProof(dir, plan, "owner.json", "config.json", "database-password", "oidc-client-secret")
	if e != nil {
		return nil, e
	}
	immutable, e := fileProof(dir, plan+string(original), "owner.json", "database-password")
	return append(original, immutable...), e
}

func fileProof(dir, plan string, names ...string) ([]byte, error) {
	inode, e := directoryID(dir)
	info, err := os.Lstat(dir)
	if e != nil || err != nil || info.Mode().Perm() != 0700 {
		return nil, initRefused
	}
	inputs := []string{plan, inode}
	for _, name := range names {
		b, id := read(filepath.Join(dir, name))
		if len(b) == 0 || id == "" {
			return nil, initRefused
		}
		inputs = append(inputs, id, sum(b))
	}
	return []byte(sum([]byte(strings.Join(inputs, "\n")))), nil
}

func (s *site) recoverInit(ctx context.Context, plan string) error {
	h, e := lock.Acquire(ctx, lock.Scope{Directory: s.dir})
	if e != nil {
		return initRefused
	}
	defer h.Close()
	if !intact(h, s.dir, plan) {
		return initRefused
	}
	return syncPath(filepath.Dir(s.dir))
}

// Refuse any additional state, including unresolved restart records.
func intact(h *lock.Handle, dir, plan string) bool {
	entries, e := limitedEntries(dir, 5)
	if e != nil || len(entries) != 5 {
		return false
	}
	receipt, e := durable.Read(h, initReceipt, 128)
	proof, err := initProof(dir, plan)
	return e == nil && err == nil && (bytes.Equal(receipt, proof) || bytes.Equal(receipt, proof[:64]))
}
