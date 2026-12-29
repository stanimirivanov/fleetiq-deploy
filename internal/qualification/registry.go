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
	"github.com/stanimirivanov/fleetiq-deploy/internal/helmoci"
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
	if method == "GET" && res.StatusCode == 200 && strings.Contains(path, "/manifests/") && (len(res.Header.Values("Content-Type")) != 1 || res.Header.Get("Content-Type") != oci.Manifest) {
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
	members, ok := helmoci.Members(raw, oci.Manifest, a.Archive)
	if !ok {
		return incomplete
	}
	for _, d := range members {
		if d.Size > 4<<20 {
			return incomplete
		}
		b, err := f.request("GET", repo(role)+"/blobs/"+d.Digest, nil, 200)
		if err != nil || int64(len(b)) != d.Size || digest(b) != d.Digest {
			return incomplete
		}
	}
	return nil
}
