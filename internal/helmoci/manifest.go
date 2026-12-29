// Package helmoci validates the single-chart manifest used by both FleetIQ readers.
package helmoci

import (
	"encoding/json"
	"regexp"
	"slices"

	"github.com/stanimirivanov/deployment-primitives/oci"
	"github.com/stanimirivanov/deployment-primitives/strictjson"
)

var digest = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

func fields(m map[string]any, names ...string) bool {
	for k, v := range m {
		if k == "annotations" {
			a, ok := v.(map[string]any)
			if !ok {
				return false
			}
			for _, value := range a {
				if _, ok := value.(string); !ok {
					return false
				}
			}
		} else if !slices.Contains(names, k) {
			return false
		}
	}
	return true
}

func descriptor(value any, media string) (oci.Descriptor, bool) {
	m, ok := value.(map[string]any)
	if !ok || !fields(m, "mediaType", "digest", "size") || m["mediaType"] != media {
		return oci.Descriptor{}, false
	}
	id, _ := m["digest"].(string)
	n, _ := m["size"].(json.Number)
	size, err := n.Int64()
	return oci.Descriptor{Digest: id, Size: size, MediaType: media}, err == nil && size > 0 && digest.MatchString(id)
}

// Members accepts a missing inline type only with independently observed
// representation evidence. Callers verify raw and both returned blobs by digest.
func Members(raw []byte, observed, archive string) ([]oci.Descriptor, bool) {
	m, err := strictjson.DecodeObject(raw, strictjson.Limits{MaxBytes: 4 << 20, MaxDepth: 16})
	if err != nil || !fields(m, "schemaVersion", "mediaType", "config", "layers") || m["schemaVersion"] != json.Number("2") {
		return nil, false
	}
	inline, present := m["mediaType"]
	if (present && inline != oci.Manifest) || (!present && observed == "") || (observed != "" && observed != oci.Manifest) {
		return nil, false
	}
	layers, _ := m["layers"].([]any)
	if len(layers) != 1 {
		return nil, false
	}
	config, ok := descriptor(m["config"], "application/vnd.cncf.helm.config.v1+json")
	layer, valid := descriptor(layers[0], "application/vnd.cncf.helm.chart.content.v1.tar+gzip")
	if !ok || !valid || layer.Digest != archive || config.Digest == layer.Digest {
		return nil, false
	}
	return []oci.Descriptor{config, layer}, true
}
