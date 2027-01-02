package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func query() *backend.QueryDataRequest {
	return &backend.QueryDataRequest{
		PluginContext: backend.PluginContext{
			OrgID: 1, PluginID: "fleetiq-history-datasource", User: &backend.User{Login: "viewer-a", Role: "Viewer"},
			DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{Type: "fleetiq-history-datasource", UID: "fleetiq-history"},
		},
		Queries: []backend.DataQuery{{RefID: "A", JSON: json.RawMessage(`{"refId":"A","datasource":{"uid":"fleetiq-history","type":"fleetiq-history-datasource"},"requestId":"` + strings.Repeat("X", 43) + `"}`)}},
	}
}

func TestRefuseBeforeTransport(t *testing.T) {
	for name, change := range map[string]func(*backend.QueryDataRequest){
		"background": func(r *backend.QueryDataRequest) { r.PluginContext.User = nil },
		"alert":      func(r *backend.QueryDataRequest) { r.Headers = map[string]string{"fromalert": "true"} },
		"wrong role": func(r *backend.QueryDataRequest) { r.PluginContext.User.Role = "Editor" },

		"other org":      func(r *backend.QueryDataRequest) { r.PluginContext.OrgID = 2 },
		"credentials":    func(r *backend.QueryDataRequest) { r.PluginContext.DataSourceInstanceSettings.User = "configured" },
		"wrong instance": func(r *backend.QueryDataRequest) { r.PluginContext.DataSourceInstanceSettings.UID = "other" },
		"destination": func(r *backend.QueryDataRequest) {
			r.PluginContext.DataSourceInstanceSettings.URL = "https://example.invalid"
		},
		"multiple": func(r *backend.QueryDataRequest) { r.Queries = append(r.Queries, r.Queries[0]) },
		"missing":  func(r *backend.QueryDataRequest) { r.Queries[0].JSON = []byte("{}") },
		"custom": func(r *backend.QueryDataRequest) {
			r.Queries[0].JSON = append([]byte(`{"asset":"other",`), r.Queries[0].JSON[1:]...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := query()
			change(r)
			s := serve(t, &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected broker call") })})
			res, err := s.QueryData(context.Background(), r)
			if err != nil || (res == nil || res.Responses["A"].Status != backend.StatusForbidden || len(res.Responses["A"].Frames) != 0) {
				t.Fatal("expected denial")
			}
		})
	}
}

func TestHistory(t *testing.T) {
	const entry = `{"event_at_ms":"1701234567890","event_time_basis":"device_recorded","property_id":"electrical.voltage","quality":"uncertain","value":{"kind":"integer","value":"9007199254740993"},"source_unit":"V"}`
	for _, tc := range []struct {
		name, body string
		status     int
		rows       int
	}{
		{"integer", "[" + entry + "]", 200, 1},
		{"empty", "[]", 200, 0},
		{"deny", "secret diagnostic", 403, -1},
		{"corrupt", "[" + entry + ",{}]", 200, -1},
		{"missing", "null", 200, -1},
		{"overflow", "[" + strings.Repeat(entry+",", 400) + entry + "]", 200, -1},
		{"redirect", "", 302, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.String() != "/history" || r.ContentLength != 0 || r.Header.Get("X-FleetIQ-Viewer") != "viewer-a" || r.Header.Get("X-FleetIQ-Request") != strings.Repeat("X", 43) {
					t.Error("wrong wire request")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})}
			s := serve(t, &server)
			res, err := s.QueryData(context.Background(), query())
			if err != nil {
				t.Fatal(err)
			}
			d := res.Responses["A"]
			if tc.rows < 0 {
				if len(d.Frames) != 0 || d.Error == nil || d.Error.Error() != "History unavailable" {
					t.Fatal("nonempty or unredacted denial")
				}
				return
			}
			if d.Error != nil || len(d.Frames) != 1 || d.Frames[0].Rows() != tc.rows {
				t.Fatal("history unavailable")
			}
			if tc.rows > 0 {
				expected := []string{"1701234567890", "device_recorded", "electrical.voltage", "uncertain", "integer", "9007199254740993"}
				for i, value := range expected {
					if d.Frames[0].Fields[i].At(0) != value {
						t.Fatal("field mismatch", i)
					}
				}
			}
		})
	}
}

func serve(t *testing.T, server *http.Server) *source {
	socket := filepath.Join(t.TempDir(), "history.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })
	return &source{socket: socket}
}

func TestCancellationClosesBrokerRequest(t *testing.T) {
	entered, closed := make(chan struct{}), make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(closed)
	})}
	s := serve(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan *backend.QueryDataResponse, 1)
	go func() { res, _ := s.QueryData(ctx, query()); done <- res }()
	select {
	case <-entered:
		cancel()
	case <-ctx.Done():
		t.Fatal("request never started")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("broker did not observe cancellation")
	}
	if res := <-done; res == nil || len(res.Responses["A"].Frames) != 0 || res.Responses["A"].Error == nil {
		t.Fatal("cancellation released data")
	}
}

func TestHealthNeverReads(t *testing.T) {
	s := serve(t, &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected health read") })})
	r, err := s.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil || r.Status != backend.HealthStatusError {
		t.Fatal("health indicated authorization")
	}
}
