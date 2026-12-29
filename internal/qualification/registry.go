package qualification

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stanimirivanov/deployment-primitives/oci"
)

type fixture struct {
	ctx             context.Context
	client          *http.Client
	host, dir, helm string
	input           Input
}

var occupied = errors.New("already present")
var missing = errors.New("manifest missing")

func (f fixture) request(method, path string, body []byte, status int) ([]byte, error) {
	req, err := http.NewRequestWithContext(f.ctx, method, "http://"+f.host+"/v2/"+path, bytes.NewReader(body))
	if err != nil {
		return nil, incomplete
	}
	req.Header.Set("Accept", oci.Manifest)
	if method == "PUT" {
		req.Header.Set("Content-Type", oci.Manifest)
	}
	res, err := f.client.Do(req)
	if err != nil {
		return nil, incomplete
	}
	defer res.Body.Close()
	if method == "GET" && res.StatusCode == 200 && strings.Contains(path, "/manifests/") && res.Header.Get("Content-Type") != oci.Manifest {
		return nil, incomplete
	}
	if method == "HEAD" && status == 404 && res.StatusCode == 200 {
		return nil, occupied
	}
	if method == "GET" && status == 200 && res.StatusCode == 404 {
		return nil, missing
	}
	if res.StatusCode != status || res.Header.Get("Link") != "" {
		return nil, incomplete
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return nil, incomplete
	}
	if method == "GET" && status == 200 && path != "_catalog" && res.Header.Get("Docker-Content-Digest") != digest(raw) {
		return nil, incomplete
	}
	return raw, nil
}

func (f fixture) empty() bool {
	b, err := f.request("GET", "_catalog", nil, 200)
	var c struct {
		Repositories *[]string `json:"repositories"`
	}
	return err == nil && json.Unmarshal(b, &c, json.RejectUnknownMembers(true)) == nil && c.Repositories != nil && len(*c.Repositories) == 0
}

func registryClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableCompression: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func repo(role string) string {
	if role == "envelope" {
		role = "release"
	}
	return "fleetiq-deploy/fleetiq-" + role
}

func manifestPath(role string) string { return repo(role) + "/manifests/" }

func (f fixture) graph(role string, a artifact) error {
	raw, err := f.request("GET", manifestPath(role)+a.OCI, nil, 200)
	if err != nil {
		return err
	}
	if digest(raw) != a.OCI {
		return incomplete
	}
	// Helm 4.3.1 omits the optional manifest mediaType in the JSON body.
	// request checks the HTTP type. Never rewrite a manifest to fit a digest.
	var m struct {
		Version     int               `json:"schemaVersion"`
		Media       string            `json:"mediaType"`
		Config      descriptor        `json:"config"`
		Layers      []descriptor      `json:"layers"`
		Annotations map[string]string `json:"annotations"`
	}
	if json.Unmarshal(raw, &m, json.RejectUnknownMembers(true)) != nil || m.Version != 2 || (m.Media != "" && m.Media != oci.Manifest) || len(m.Layers) != 1 || m.Layers[0].Digest != a.Archive || m.Config.Media != "application/vnd.cncf.helm.config.v1+json" || m.Layers[0].Media != "application/vnd.cncf.helm.chart.content.v1.tar+gzip" {
		return incomplete
	}
	for _, d := range []descriptor{m.Config, m.Layers[0]} {
		if !hash.MatchString(d.Digest) || d.Size <= 0 || d.Size > 4<<20 {
			return incomplete
		}
		b, err := f.request("GET", repo(role)+"/blobs/"+d.Digest, nil, 200)
		if err != nil || len(b) != d.Size || digest(b) != d.Digest {
			return incomplete
		}
	}
	return nil
}

type descriptor struct {
	Media  string `json:"mediaType"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}
