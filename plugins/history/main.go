package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

const pluginID = "fleetiq-history-datasource"
const uid = "fleetiq-history"

var viewerID = regexp.MustCompile("^[a-z0-9-]{1,128}$")
var binding = regexp.MustCompile("^[A-Za-z0-9_-]{43}$")

type source struct{ socket string }

type model struct {
	RequestID  string `json:"requestId"`
	Ref        string `json:"refId"`
	Datasource struct {
		Type string `json:"type"`
		UID  string `json:"uid"`
	} `json:"datasource"`
	Interval     int64 `json:"intervalMs"`
	Points       int64 `json:"maxDataPoints"`
	DatasourceID int64 `json:"datasourceId"`
}

func authorize(r *backend.QueryDataRequest) (string, bool) {
	c := r.PluginContext
	ds := c.DataSourceInstanceSettings
	if c.OrgID != 1 || c.PluginID != pluginID ||
		c.User == nil || c.User.Role != "Viewer" || !viewerID.MatchString(c.User.Login) ||
		ds == nil || ds.Type != pluginID || ds.UID != uid || ds.URL != "" ||
		ds.User != "" || ds.BasicAuthUser != "" || ds.BasicAuthEnabled || len(ds.DecryptedSecureJSONData) != 0 || len(r.Queries) != 1 {
		return "", false
	}
	for name := range r.Headers {
		if strings.EqualFold(name, backend.FromAlertHeaderName) || strings.EqualFold(name, "X-Grafana-From-Alert") {
			return "", false
		}
	}
	q := r.Queries[0]
	if q.RefID != "A" || q.QueryType != "" || len(q.JSON) > 2048 {
		return "", false
	}
	var m model
	dec := json.NewDecoder(bytes.NewReader(q.JSON))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF ||
		m.Ref != "A" || m.Datasource.Type != pluginID || m.Datasource.UID != uid ||
		!binding.MatchString(m.RequestID) {
		return "", false
	}
	return m.RequestID, true
}

func (s *source) QueryData(ctx context.Context, r *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	response.Responses["A"] = backend.ErrDataResponse(backend.StatusForbidden, "History unavailable")
	if key, ok := authorize(r); ok && ctx.Err() == nil {
		if f := s.history(ctx, key, r.PluginContext.User.Login); f != nil && ctx.Err() == nil {
			response.Responses["A"] = backend.DataResponse{Frames: data.Frames{f}, Status: backend.StatusOK}
		}
	}
	return response, nil
}

func (s *source) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: "Interactive Viewer required"}, nil
}

func main() {
	dir := os.Getenv("FLEETIQ_HISTORY_SOCKET_DIR")
	if dir == "" {
		dir = "/run/fleetiq"
	}
	if !filepath.IsAbs(dir) {
		os.Exit(1)
	}
	s := &source{socket: filepath.Join(dir, "history.sock")}
	if err := backend.Manage(pluginID, backend.ServeOpts{QueryDataHandler: s, CheckHealthHandler: s}); err != nil {
		os.Exit(1)
	}
}
