// Package manifests owns FleetIQ's offline manifest verification policy.
package manifests

import (
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	maxBinaryBytes = 256 << 20
	maxSchemaBytes = 16 << 20
)

// Input identifies one reviewed cache member. The shared input-set verifier is
// responsible for opening it with link, size, digest and aggregate checks.
type Input struct {
	Name     string
	SHA256   string
	MaxBytes int64
}

type platform struct {
	BinarySHA256 string `json:"binarySha256"`
}
type tool struct {
	Version     string              `json:"version"`
	VersionArgs []string            `json:"versionArgs"`
	Platforms   map[string]platform `json:"platforms"`
}
type schema struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	File       string `json:"file"`
	SHA256     string `json:"sha256"`
}

type lockDeclaration struct {
	Kubernetes string          `json:"kubernetes"`
	Format     string          `json:"format"`
	Tools      map[string]tool `json:"tools"`
	Schemas    []schema        `json:"schemas"`
}

// Lock is an admitted, immutable declaration. Zero values cannot select inputs.
type Lock struct{ declaration lockDeclaration }

func (l Lock) KubernetesVersion() string { return l.declaration.Kubernetes }

var versionCommands = map[string][]string{
	"helm":        {"version", "--short"},
	"kustomize":   {"version"},
	"kubeconform": {"-v"},
	"conftest":    {"--version"},
}

var toolOrder = []string{"conftest", "helm", "kustomize", "kubeconform"}

func validDigest(value string) bool {
	bytes, err := hex.DecodeString(value)
	return err == nil && len(bytes) == 32 && value == strings.ToLower(value)
}

// ParseLock checks the owner-specific selection. The caller supplies reviewed
// lock bytes (the installed command embeds them). This does not verify files.
func ParseLock(bytes []byte) (Lock, error) {
	var lock lockDeclaration
	if err := json.Unmarshal(bytes, &lock); err != nil {
		return Lock{}, errors.New("invalid manifest tool declaration")
	}
	if lock.Format != "fleetiq-manifest-tools.v1" || lock.Kubernetes != "1.35.0" || len(lock.Tools) != len(versionCommands) {
		return Lock{}, errors.New("unsupported manifest tool declaration")
	}
	for name, args := range versionCommands {
		t, found := lock.Tools[name]
		p, supported := t.Platforms["linux-x64"]
		if !found || !supported || len(t.Platforms) != 1 || !slices.Equal(t.VersionArgs, args) || !validVersion(t.Version) || !validDigest(p.BinarySHA256) {
			return Lock{}, fmt.Errorf("invalid reviewed tool: %s", name)
		}
	}
	if len(lock.Schemas) == 0 {
		return Lock{}, errors.New("no reviewed manifest schemas")
	}
	names := make(map[string]bool)
	gvks := make(map[string]bool)
	for _, s := range lock.Schemas {
		version := s.APIVersion[strings.LastIndex(s.APIVersion, "/")+1:]
		if !identifier(s.Kind) || !identifier(version) || s.File != strings.ToLower(s.Kind)+"_"+version+".json" || !validDigest(s.SHA256) || names[s.File] || gvks[s.APIVersion+"/"+s.Kind] {
			return Lock{}, errors.New("invalid or duplicate reviewed schema")
		}
		names[s.File] = true
		gvks[s.APIVersion+"/"+s.Kind] = true
	}
	return Lock{declaration: lock}, nil
}

func identifier(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func validVersion(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func (l Lock) Inputs(goos, goarch string) ([]Input, error) {
	if l.declaration.Format == "" {
		return nil, errors.New("manifest tool declaration unavailable")
	}
	if goos != "linux" || goarch != "amd64" {
		return nil, errors.New("manifest tools require Linux amd64")
	}
	entries := make([]Input, 0, len(l.declaration.Tools)+len(l.declaration.Schemas))
	for _, name := range toolOrder {
		entries = append(entries, Input{Name: name, SHA256: l.declaration.Tools[name].Platforms["linux-x64"].BinarySHA256, MaxBytes: maxBinaryBytes})
	}
	for _, s := range l.declaration.Schemas {
		entries = append(entries, Input{Name: "schemas/" + s.File, SHA256: s.SHA256, MaxBytes: maxSchemaBytes})
	}
	return entries, nil
}
