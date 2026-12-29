package restart

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/stanimirivanov/deployment-primitives/bounded"
	"github.com/stanimirivanov/deployment-primitives/durable"
	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/deployment-primitives/process"
	"github.com/stanimirivanov/fleetiq-deploy/local"
	"golang.org/x/sys/unix"
)

var sourceRefused = errors.New("sources refused: check reviewed lock, local bundles, ignored paths and vacant destinations")
var sourceInterrupted = errors.New("sources incomplete: preserve .local/sources and observe with --recover and original digest; investigate partial state before retrying")

type sourcePin struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}
type sourcePlan struct {
	Root, ID, Lock, Ignore string
	Pins                   [2]sourcePin
	Bundles                [2]string
	Parents                [2]string
}

var roles = [2]string{"platform", "ui"}
var sourceCommit = regexp.MustCompile("^[0-9a-f]{40}$")

func (p sourcePlan) token() string {
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return sum(b)
}

type sourceGit struct{ exe *os.File }

func (g sourceGit) run(ctx context.Context, dir string, args ...string) (string, error) {
	spec := process.Spec{Executable: g.exe, MaxStdout: 16 << 20, MaxStderr: 1 << 20, Timeout: 2 * time.Minute, Cleanup: 2 * time.Second}
	env := []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	argv := append([]string{g.exe.Name(), "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)
	result, e := process.Run(ctx, spec.WithInvocation(argv, dir, env, nil))
	return string(result.Stdout()), e
}

func sourceHash(ctx context.Context, path string) (string, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", sourceRefused
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return "", sourceRefused
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		return "", sourceRefused
	}
	h := sha256.New()
	if _, e := bounded.Copy(ctx, h, f, 2<<30); e != nil {
		return "", sourceRefused
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (g sourceGit) inspect(ctx context.Context, root string) (sourcePlan, error) {
	p := sourcePlan{Root: root}
	var e error
	if p.ID, e = directoryID(root); e != nil {
		return p, sourceRefused
	}
	raw, _ := read(root + "/local/artifacts.lock.json")
	reviewed, e := local.LocalBase().ReadFile("artifacts.lock.json")
	var selection struct {
		Sources map[string]sourcePin `json:"sources"`
	}
	if e != nil || !bytes.Equal(raw, reviewed) || json.Unmarshal(raw, &selection) != nil || len(selection.Sources) != 2 {
		return p, sourceRefused
	}
	p.Lock = sum(raw)
	p.Pins = [2]sourcePin{selection.Sources["platform"], selection.Sources["ux"]}
	ignore, _ := read(root + "/.gitignore")
	if len(ignore) == 0 {
		return p, sourceRefused
	}
	p.Ignore = sum(ignore)
	if prefix, e := g.run(ctx, root, "rev-parse", "--show-toplevel"); e != nil || prefix != root+"\n" {
		return p, sourceRefused
	}
	if tracked, e := g.run(ctx, root, "ls-files", "--", ".local", "target"); e != nil || tracked != "" {
		return p, sourceRefused
	}
	if _, e = directoryID(root + "/target"); e != nil {
		return p, sourceRefused
	}
	// Require the entire staging area to be ignored, including the receipt.
	if _, e = g.run(ctx, root, "check-ignore", "--quiet", ".local/"); e != nil {
		return p, sourceRefused
	}
	for i, name := range roles {
		pin := p.Pins[i]
		if pin.Repository != "https://github.com/stanimirivanov/fleetiq-"+name+".git" || !sourceCommit.MatchString(pin.Commit) {
			return p, sourceRefused
		}
		bundle := "target/" + name + ".bundle"
		for _, path := range []string{bundle, ".local/sources/" + name} {
			if _, e = g.run(ctx, root, "check-ignore", "--quiet", path); e != nil {
				return p, sourceRefused
			}
		}
		if p.Bundles[i], e = sourceHash(ctx, root+"/"+bundle); e != nil {
			return p, sourceRefused
		}
		refs, e := g.run(ctx, root, "bundle", "list-heads", root+"/"+bundle)
		if e != nil || !strings.Contains("\n"+refs, "\n"+pin.Commit+" ") {
			return p, sourceRefused
		}
	}
	for i, path := range []string{root + "/.local", root + "/.local/sources"} {
		if _, e = os.Lstat(path); os.IsNotExist(e) {
			break
		}
		if p.Parents[i], e = directoryID(path); e != nil {
			return p, sourceRefused
		}
	}
	return p, nil
}

func (g sourceGit) prepare(ctx context.Context, dir, bundle string, pin sourcePin) error {
	if os.Mkdir(dir, 0700) != nil {
		return sourceRefused
	}
	for _, cmd := range [][]string{
		{"init", "--template="},
		{"bundle", "unbundle", bundle},
		{"fsck", "--strict", "--no-reflogs", pin.Commit},
		{"remote", "add", "origin", pin.Repository},
	} {
		if _, e := g.run(ctx, dir, cmd...); e != nil {
			return sourceRefused
		}
	}
	tree, e := g.run(ctx, dir, "ls-tree", "-rz", pin.Commit)
	if e != nil {
		return sourceRefused
	}
	for entry := range strings.SplitSeq(tree, "\x00") {
		_, path, _ := strings.Cut(entry, "\t")
		if entry != "" && (!strings.HasPrefix(entry, "100") || filepath.Base(path) == ".gitmodules") {
			return sourceRefused
		}
	}
	if _, e = g.run(ctx, dir, "checkout", "--detach", pin.Commit); e != nil {
		return sourceRefused
	}
	if head, e := g.run(ctx, dir, "rev-parse", "HEAD"); e != nil || head != pin.Commit+"\n" {
		return sourceRefused
	}
	if status, e := g.run(ctx, dir, "status", "--porcelain", "--ignored"); e != nil || status != "" {
		return sourceRefused
	}
	return nil
}

// Observe the complete private checkouts without invoking Git in either one.
func fingerprint(ctx context.Context, base string) (string, error) {
	h := sha256.New()
	for _, name := range roles {
		e := filepath.WalkDir(base+"/"+name, func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			info, e := d.Info()
			if e != nil {
				return e
			}
			var hash string
			if d.IsDir() {
				hash, e = directoryID(path)
			} else if info.Mode().IsRegular() {
				hash, e = sourceHash(ctx, path)
			} else {
				return sourceRefused
			}
			if e != nil {
				return e
			}
			fmt.Fprintf(h, "%q %o %s\n", path[len(base):], info.Mode(), hash)
			return ctx.Err()
		})
		if e != nil {
			return "", sourceRefused
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type sourceReceipt struct {
	Plan    sourcePlan
	Parents [2]string
	Tree    string
}

func (g sourceGit) observeSources(ctx context.Context, p sourcePlan) (sourceReceipt, error) {
	cache := p.Root + "/.local/sources"
	stage := cache + "/.prepare"
	var r sourceReceipt
	l, e := lock.Acquire(ctx, lock.Scope{Directory: stage})
	if e != nil {
		return r, sourceInterrupted
	}
	defer l.Close()
	if entries, e := limitedEntries(stage, 1); e != nil || len(entries) != 1 {
		return r, sourceInterrupted
	}
	b, e := durable.Read(l, "receipt", 8192)
	if e != nil || json.Unmarshal(b, &r, json.RejectUnknownMembers(true)) != nil || r.Parents != p.Parents {
		return r, sourceInterrupted
	}
	p.Parents = r.Plan.Parents
	if p != r.Plan {
		return r, sourceInterrupted
	}
	tree, e := fingerprint(ctx, cache)
	if e != nil || tree != r.Tree {
		return r, sourceInterrupted
	}
	return r, nil
}

func sources(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 0 && (len(args) != 2 || (args[0] != "--execute" && args[0] != "--recover") || !digest.MatchString(args[1])) {
		return ErrUsage
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	root, e := os.Getwd()
	if e != nil {
		return sourceRefused
	}
	h, e := lock.Acquire(ctx, lock.Scope{Directory: root})
	if e != nil {
		return sourceRefused
	}
	defer h.Close()
	exe, e := os.Open("/usr/bin/git")
	if e != nil {
		return sourceRefused
	}
	defer exe.Close()
	g := sourceGit{exe}
	p, e := g.inspect(ctx, root)
	if e != nil {
		return sourceRefused
	}
	cache := root + "/.local/sources"
	stage := cache + "/.prepare"
	// Bound only the variable-length root. The remaining fields have fixed
	// formats and fit in the other half of the 8192-byte receipt budget.
	if encoded, err := json.Marshal(root); err != nil || len(encoded) > 4096 || p.token() == "" {
		return sourceRefused
	}
	if len(args) > 0 && args[0] == "--recover" {
		r, e := g.observeSources(ctx, p)
		if e != nil || r.Plan.token() != args[1] {
			return sourceInterrupted
		}
		_, e = fmt.Fprintln(out, "recovered reviewed sources", args[1])
		return e
	}
	for _, path := range []string{stage, cache + "/platform", cache + "/ui"} {
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			return sourceRefused
		}
	}
	if len(args) == 0 {
		var preview strings.Builder
		fmt.Fprintf(&preview, "Create detached checkouts under %q\n", cache)
		for i, name := range roles {
			fmt.Fprintf(&preview, "%s %s %s bundle sha256 %s\n", name, p.Pins[i].Repository, p.Pins[i].Commit, p.Bundles[i])
		}
		_, e = fmt.Fprintln(out, preview.String()+"preview", p.token())
		return e
	}
	if p.token() != args[1] {
		return sourceRefused
	}
	return g.publish(ctx, p, cache, stage, out)
}

func (g sourceGit) publish(ctx context.Context, p sourcePlan, cache, stage string, out io.Writer) error {
	r := sourceReceipt{Plan: p}
	for i, path := range []string{p.Root + "/.local", cache} {
		if p.Parents[i] == "" && (os.Mkdir(path, 0700) != nil || syncPath(filepath.Dir(path)) != nil) {
			return sourceRefused
		}
		id, e := directoryID(path)
		if e != nil || p.Parents[i] != "" && id != p.Parents[i] {
			return sourceRefused
		}
		r.Parents[i] = id
	}
	if os.Mkdir(stage, 0700) != nil || syncPath(cache) != nil {
		return sourceInterrupted
	}
	l, e := lock.Acquire(ctx, lock.Scope{Directory: stage})
	if e != nil {
		return sourceInterrupted
	}
	defer l.Close()
	for i, name := range roles {
		if g.prepare(ctx, stage+"/"+name, p.Root+"/target/"+name+".bundle", p.Pins[i]) != nil {
			return sourceInterrupted
		}
	}
	r.Tree, e = fingerprint(ctx, stage)
	if e != nil {
		return sourceInterrupted
	}
	b, e := json.Marshal(r)
	if e != nil || durable.CreateOnce(l, "receipt", b) != nil {
		return sourceInterrupted
	}
	p.Parents = r.Parents
	if current, e := g.inspect(ctx, p.Root); e != nil || current != p {
		return sourceInterrupted
	}
	if tree, e := fingerprint(ctx, stage); e != nil || tree != r.Tree {
		return sourceInterrupted
	}
	for _, name := range roles {
		if ctx.Err() != nil || unix.Renameat2(unix.AT_FDCWD, stage+"/"+name, unix.AT_FDCWD, cache+"/"+name, unix.RENAME_NOREPLACE) != nil || syncPath(cache) != nil || syncPath(stage) != nil {
			return sourceInterrupted
		}
	}
	_, e = fmt.Fprintln(out, "prepared reviewed sources", r.Plan.token())
	return e
}
