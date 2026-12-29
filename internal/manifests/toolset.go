package manifests

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
)

// VerifiedInputs is the read-only snapshot boundary of deployment-primitives
// inputset.VerifiedSet. It must represent the entire successfully verified set.
// OpenToolset never reopens a cache pathname and never acquires an input.
type VerifiedInputs interface {
	Open(string) (io.ReadCloser, error)
}

// Invocation describes an offline native command. The D2 process adapter must
// enforce the timeout, output bounds, group cleanup and diagnostic redaction.
type Invocation struct {
	Program        string
	Args           []string
	Dir            string
	Env            []string
	Timeout        time.Duration
	MaxOutputBytes int64
}

type Executor func(context.Context, Invocation) ([]byte, error)

type Toolset struct {
	directory string
	execute   Executor
}

// OpenToolset materializes the verified snapshots into a private directory,
// checks all schema references, then verifies each native tool version.
// A failed check does not yield a callable toolset.
func OpenToolset(ctx context.Context, lock Lock, inputs VerifiedInputs, execute Executor) (*Toolset, error) {
	if inputs == nil || execute == nil {
		return nil, errors.New("verified inputs and bounded process adapter required")
	}
	entries, err := lock.Inputs(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "fleetiq-manifest-tools-")
	if err != nil {
		return nil, errors.New("cannot create private manifest tool directory")
	}
	session := &Toolset{directory: directory, execute: execute}
	fail := func(err error) (*Toolset, error) { return nil, errors.Join(err, session.Close()) }
	for _, name := range []string{"schemas", "work", "home", "helm-config", "helm-cache", "helm-data", "no-plugins", "xdg-config", "xdg-cache"} {
		if err := os.Mkdir(filepath.Join(directory, name), 0700); err != nil {
			return fail(errors.New("cannot isolate manifest inputs"))
		}
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		path := filepath.Join(directory, entry.Name)
		mode := os.FileMode(0500)
		if strings.HasPrefix(entry.Name, "schemas/") {
			mode = 0400
		}
		if err := storeSnapshot(inputs, entry.Name, path, mode); err != nil {
			return fail(err)
		}
		if mode == 0400 {
			bytes, err := os.ReadFile(path)
			if err != nil || checkLocalSchema(bytes) != nil {
				return fail(errors.New("invalid or external manifest schema reference"))
			}
		}
	}
	for _, name := range toolOrder {
		tool := lock.declaration.Tools[name]
		bytes, err := session.run(ctx, name, tool.VersionArgs, filepath.Join(directory, "work"))
		if err != nil {
			return fail(err)
		}
		if !versionMatches(name, tool.Version, string(bytes)) {
			return fail(fmt.Errorf("unexpected manifest tool version: %s", name))
		}
	}
	return session, nil
}

func storeSnapshot(inputs VerifiedInputs, name, path string, mode os.FileMode) error {
	source, err := inputs.Open(name)
	if err != nil {
		return errors.New("verified manifest member unavailable")
	}
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		_ = source.Close()
		return errors.New("cannot create private manifest member")
	}
	_, copyErr := io.Copy(target, source)
	targetErr := target.Close()
	sourceErr := source.Close()
	if copyErr != nil || targetErr != nil || sourceErr != nil {
		return errors.New("cannot stage verified manifest member")
	}
	return nil
}

func checkLocalSchema(bytes []byte) error {
	var value map[string]any
	if err := json.Unmarshal(bytes, &value); err != nil || value == nil {
		return errors.New("invalid schema JSON")
	}
	return localReferences(value)
}

func localReferences(value any) error {
	switch item := value.(type) {
	case map[string]any:
		for name, child := range item {
			if name == "$ref" || name == "$dynamicRef" || name == "$recursiveRef" {
				ref, ok := child.(string)
				if !ok || !strings.HasPrefix(ref, "#") {
					return errors.New("external schema reference")
				}
			}
			if err := localReferences(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range item {
			if err := localReferences(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func versionMatches(name, want, observed string) bool {
	observed = strings.TrimSpace(observed)
	if name == "conftest" {
		observed = strings.TrimPrefix(observed, "Conftest: ")
	}
	observed = strings.TrimPrefix(observed, "v")
	if !strings.HasPrefix(observed, want) {
		return false
	}
	suffix := strings.TrimPrefix(observed, want)
	if suffix == "" {
		return true
	}
	r := []rune(suffix)[0]
	return r == '+' || unicode.IsSpace(r)
}

func (s *Toolset) SchemaLocation() string {
	return filepath.Join(s.directory, "schemas", "{{.ResourceKind}}_{{.ResourceAPIVersion}}.json")
}

// Run is restricted to the four reviewed tools. Arguments are constructed by
// the individual offline qualification fixture, never from operator input.
func (s *Toolset) Run(ctx context.Context, name string, args []string, dir string) ([]byte, error) {
	if s.directory == "" {
		return nil, errors.New("manifest toolset closed")
	}
	if _, ok := versionCommands[name]; !ok || !filepath.IsAbs(dir) {
		return nil, errors.New("unregistered manifest invocation")
	}
	return s.run(ctx, name, args, dir)
}

func (s *Toolset) run(ctx context.Context, name string, args []string, dir string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root := s.directory
	call := Invocation{
		Program: filepath.Join(root, name), Args: args, Dir: dir, Timeout: 120 * time.Second, MaxOutputBytes: 16 << 20,
		Env: []string{
			"PATH=/dev/null", "HOME=" + filepath.Join(root, "home"), "LANG=C", "LC_ALL=C",
			"XDG_DATA_HOME=/dev/null", "XDG_CONFIG_HOME=" + filepath.Join(root, "xdg-config"), "XDG_CACHE_HOME=" + filepath.Join(root, "xdg-cache"),
			"KUBECONFIG=" + filepath.Join(root, "unused-kubeconfig"), "HELM_PLUGINS=" + filepath.Join(root, "no-plugins"),
			"HELM_CONFIG_HOME=" + filepath.Join(root, "helm-config"), "HELM_CACHE_HOME=" + filepath.Join(root, "helm-cache"), "HELM_DATA_HOME=" + filepath.Join(root, "helm-data"),
		},
	}
	bytes, err := s.execute(ctx, call)
	if err == errRejected {
		return nil, fmt.Errorf("%s: %w", name, errRejected)
	}
	if err != nil {
		return nil, fmt.Errorf("manifest tool failed: %s", name)
	}
	return bytes, nil
}

func (s *Toolset) Close() error {
	if s.directory == "" {
		return nil
	}
	if err := os.RemoveAll(s.directory); err != nil {
		return errors.New("manifest tool cleanup failed")
	}
	s.directory = ""
	return nil
}
