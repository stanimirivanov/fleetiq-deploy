// Command stage-manifests stages locked public archives and schema
// sources in a new private directory. The installed verifier never downloads.
package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stanimirivanov/fleetiq-deploy/tools/manifests"
	"go.yaml.in/yaml/v3"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: stage-manifests (SOURCES|--download) NEW_CACHE")
		os.Exit(2)
	}
	if err := stage(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type platform struct {
	URL        string `json:"url"`
	Executable string `json:"executable"`
	SHA        string `json:"sha256"`
	Binary     string `json:"binarySha256"`
}
type declaration struct {
	Tools map[string]struct {
		Platforms map[string]platform `json:"platforms"`
	} `json:"tools"`
	Schemas []struct {
		URL  string `json:"url"`
		File string `json:"file"`
		API  string `json:"apiVersion"`
		SHA  string `json:"sha256"`
		CRD  string `json:"crdSha256"`
	} `json:"schemas"`
}

func verified(r io.Reader, limit int64, digest string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(b)) > limit || fmt.Sprintf("%x", sha256.Sum256(b)) != digest {
		return nil, errors.New("source size or digest mismatch")
	}
	return b, nil
}
func source(root *os.Root, name, rawURL, digest string) ([]byte, error) {
	if root == nil {
		return fetch(rawURL, digest)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return verified(f, 128<<20, digest)
}
func executable(b []byte, p platform) ([]byte, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	reader := tar.NewReader(io.LimitReader(z, 512<<20))
	for {
		h, err := reader.Next()
		if err != nil {
			return nil, err
		}
		if h.Name == p.Executable && h.Typeflag == tar.TypeReg {
			return verified(reader, 256<<20, p.Binary)
		}
	}
}

func stage(src, dest string) (err error) {
	var lock declaration
	if err = json.Unmarshal([]byte(manifestlock.Reviewed()), &lock); err != nil {
		return err
	}
	var root *os.Root
	if src != "--download" {
		root, err = os.OpenRoot(src)
		if err != nil {
			return err
		}
		defer root.Close()
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dest))
		}
	}()
	if err = os.Mkdir(filepath.Join(dest, "schemas"), 0700); err != nil {
		return err
	}
	for name, tool := range lock.Tools {
		p := tool.Platforms["linux-x64"]
		if filepath.Base(name) != name || p.Executable == "" {
			return errors.New("invalid tool")
		}
		b, err := source(root, name, p.URL, p.SHA)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		binary, err := executable(b, p)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err = os.WriteFile(filepath.Join(dest, name), binary, 0500); err != nil {
			return err
		}
	}
	for _, s := range lock.Schemas {
		if filepath.Base(s.File) != s.File {
			return errors.New("invalid schema")
		}
		b, err := source(root, s.File, s.URL, cmp.Or(s.CRD, s.SHA))
		if err != nil {
			return fmt.Errorf("%s: %w", s.File, err)
		}
		if s.CRD != "" {
			_, version, _ := strings.Cut(s.API, "/")
			b, err = extract(b, version)
			if err != nil {
				return err
			}
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != s.SHA {
			return fmt.Errorf("%s: derived schema digest mismatch", s.File)
		}
		if err = os.WriteFile(filepath.Join(dest, "schemas", s.File), b, 0400); err != nil {
			return err
		}
	}
	return nil
}

func extract(b []byte, version string) ([]byte, error) {
	var crd struct {
		Spec struct {
			Versions []struct {
				Name   string
				Schema struct {
					OpenAPI yaml.Node `yaml:"openAPIV3Schema"`
				}
			}
		}
	}
	if err := yaml.Unmarshal(b, &crd); err != nil {
		return nil, err
	}
	for _, v := range crd.Spec.Versions {
		if v.Name == version {
			var buf bytes.Buffer
			if err := orderedJSON(&buf, &v.Schema.OpenAPI); err != nil {
				return nil, err
			}
			return buf.Bytes(), nil
		}
	}
	return nil, errors.New("missing CRD version")
}

// The reviewed JSON digest includes source mapping order.
func orderedJSON(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		open, close := '[', ']'
		if n.Kind == yaml.MappingNode {
			open, close = '{', '}'
		}
		buf.WriteRune(open)
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 1 {
				buf.WriteByte(':')
			} else if i > 0 {
				buf.WriteByte(',')
			}
			if err := orderedJSON(buf, c); err != nil {
				return err
			}
		}
		buf.WriteRune(close)
	case yaml.ScalarNode:
		var value any
		if err := n.Decode(&value); err != nil {
			return err
		}
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		buf.Write(b)
	default:
		return errors.New("unsupported schema node")
	}
	return nil
}
