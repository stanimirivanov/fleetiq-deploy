package release

import (
	"context"
	"encoding/json/v2"
	"io"
	"regexp"
	"strings"

	"github.com/stanimirivanov/deployment-primitives/oci"
)

const (
	helmConfig  = "application/vnd.cncf.helm.config.v1+json"
	helmLayer   = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	imageConfig = "application/vnd.oci.image.config.v1+json"
)

var hashPattern = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

func (b bundle) blob(id string, max int64) []byte {
	if !hashPattern.MatchString(id) {
		return nil
	}
	raw := b.read(id[7:], max)
	if len(raw) == 0 || digest(raw) != id {
		return nil
	}
	return raw
}

type descriptor struct {
	Digest   string `json:"digest"`
	Media    string `json:"mediaType"`
	Platform struct {
		OS      string `json:"os"`
		Arch    string `json:"architecture"`
		Variant string `json:"variant"`
	} `json:"platform"`
}
type document struct {
	descriptor
	Children []descriptor `json:"manifests"`
	Config   descriptor   `json:"config"`
	Layers   []descriptor `json:"layers"`
}

func (b bundle) graph(ref, repo, archive string, src source) bool {
	id, ok := strings.CutPrefix(ref, "ghcr.io/"+repo+"@")
	if !ok {
		return false
	}
	raw := b.blob(id, 4<<20)
	var doc document
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	root := oci.Descriptor{Digest: id, Size: int64(len(raw)), MediaType: doc.Media}
	p := oci.Policy{Root: root, Members: 512, MemberBytes: 1 << 30, TotalBytes: 4 << 30}
	if archive != "" {
		if doc.Media != oci.Manifest || len(doc.Layers) != 1 || doc.Layers[0].Digest != archive {
			return false
		}
		p.Configs = []string{helmConfig}
		p.Layers = []string{helmLayer}
	} else {
		if (doc.Media != oci.Index && doc.Media != oci.DockerList) || len(doc.Children) > 16 {
			return false
		}
		p.Platform = oci.Platform{OS: "linux", Architecture: "amd64"}
		p.Configs = []string{imageConfig, "application/vnd.docker.container.image.v1+json"}
		p.Layers = []string{"application/vnd.oci.image.layer.v1.tar+gzip", "application/vnd.oci.image.layer.v1.tar+zstd", "application/vnd.docker.image.rootfs.diff.tar.gzip", "application/vnd.in-toto+json"}
	}
	_, err := oci.VerifyGraph(b.ctx, func(_ context.Context, d oci.Descriptor) (io.ReadCloser, string, error) {
		f, e := b.open(d.Digest[7:], p.MemberBytes)
		if e != nil {
			return nil, "", e
		}
		return f, d.MediaType, nil
	}, root, p)
	if err != nil {
		return false
	}
	if archive != "" {
		return true
	}
	var selected document
	for _, child := range doc.Children {
		var m document
		if json.Unmarshal(b.blob(child.Digest, 4<<20), &m) != nil || len(m.Layers) > 256 {
			return false
		}
		if child.Platform.OS == "linux" && child.Platform.Arch == "amd64" && child.Platform.Variant == "" {
			selected = m
		}
	}
	for _, l := range selected.Layers {
		if l.Media == "application/vnd.in-toto+json" {
			return false
		}
	}
	var image struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if json.Unmarshal(b.blob(selected.Config.Digest, 4<<20), &image) != nil {
		return false
	}
	labels := image.Config.Labels
	return labels["org.opencontainers.image.revision"] == src.Revision && labels["org.opencontainers.image.source"] == "https://github.com/"+src.Repository
}
