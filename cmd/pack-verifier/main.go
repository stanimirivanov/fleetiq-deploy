// Command pack-verifier writes an offline, single-platform OCI layout.
// The output directory must be new. No daemon, network or registry is used.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/stanimirivanov/deployment-primitives/oci"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func digest(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }
func encode(v any) []byte      { b, err := json.Marshal(v, json.Deterministic(true)); must(err); return b }

type descriptor struct {
	Media  string `json:"mediaType"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

func main() {
	if len(os.Args) != 4 {
		panic("usage: pack-verifier STATIC_VERIFIER PINNED_HELM NEW_DIRECTORY")
	}
	dir := os.Args[3]
	must(os.Mkdir(dir, 0700))
	must(os.MkdirAll(filepath.Join(dir, "blobs", "sha256"), 0700))
	write := func(name string, b []byte) { must(os.WriteFile(filepath.Join(dir, name), b, 0600)) }
	blob := func(media string, b []byte) descriptor {
		id := digest(b)
		write("blobs/sha256/"+id[7:], b)
		return descriptor{media, id, len(b)}
	}
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	for i, name := range []string{"oci-verifier", "helm"} {
		raw, err := os.ReadFile(os.Args[i+1])
		must(err)
		if name == "helm" && digest(raw) != "sha256:b66cb19f2b31f9d427632ea6c4b4a1ff89b74ecaeaee323cd166da41a7af53bd" {
			panic("unexpected Helm")
		}
		must(tw.WriteHeader(&tar.Header{Name: name, Mode: 0555, Size: int64(len(raw)), Format: tar.FormatUSTAR}))
		_, err = tw.Write(raw)
		must(err)
	}
	must(tw.Close())
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, err := zw.Write(layer.Bytes())
	must(err)
	must(zw.Close())
	config := blob("application/vnd.oci.image.config.v1+json", encode(map[string]any{
		"architecture": "amd64", "os": "linux", "config": map[string]any{"User": "65532:65532", "Entrypoint": []string{"/oci-verifier"}},
		"rootfs": map[string]any{"type": "layers", "diff_ids": []string{digest(layer.Bytes())}},
	}))
	content := blob("application/vnd.oci.image.layer.v1.tar+gzip", compressed.Bytes())
	manifest := blob(oci.Manifest, encode(map[string]any{"schemaVersion": 2, "mediaType": oci.Manifest, "config": config, "layers": []descriptor{content}}))
	write("oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`))
	write("index.json", encode(map[string]any{"schemaVersion": 2, "mediaType": oci.Index, "manifests": []descriptor{manifest}}))
	// Let a closed stdout report EPIPE so the operator learns the layout exists.
	signal.Ignore(syscall.SIGPIPE)
	if !writeDigest(os.Stdout, manifest.Digest) {
		fmt.Fprintln(os.Stderr, "pack-verifier: layout complete, digest output failed")
		os.Exit(1)
	}
}

func writeDigest(out io.Writer, id string) bool {
	line := []byte(id + "\n")
	n, err := out.Write(line)
	return err == nil && n == len(line)
}
