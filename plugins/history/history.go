package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type observation struct {
	Event    string  `json:"event_at_ms"`
	Basis    string  `json:"event_time_basis"`
	Property string  `json:"property_id"`
	Quality  string  `json:"quality"`
	Unit     *string `json:"source_unit"`
	Value    struct {
		Kind  string `json:"kind"`
		Value any    `json:"value"`
	} `json:"value"`
}

func (s *source) history(ctx context.Context, key, viewer string) *data.Frame {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", s.socket)
		}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://broker/history", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-FleetIQ-Request", key)
	req.Header.Set("X-FleetIQ-Viewer", viewer)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Type") != "application/json" {
		return nil
	}
	const maxSize = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(body) > maxSize {
		return nil
	}
	var rows []observation
	if json.Unmarshal(body, &rows) != nil || rows == nil || len(rows) > 400 {
		return nil
	}
	return frame(rows)
}

func frame(rows []observation) *data.Frame {
	fields := []string{"event_at_ms", "event_time_basis", "property_id", "quality", "kind", "value"}
	f := data.NewFrame("History")
	f.RefID = "A"
	for _, name := range fields {
		f.Fields = append(f.Fields, data.NewField(name, nil, []string{}))
	}
	f.Fields = append(f.Fields, data.NewField("source_unit", nil, []*string{}))
	for _, r := range rows {
		ms, err := strconv.ParseInt(r.Event, 10, 64)
		if err != nil || strconv.FormatInt(ms, 10) != r.Event || r.Property == "" ||
			!slices.Contains([]string{"good", "uncertain", "invalid"}, r.Quality) ||
			!slices.Contains([]string{"device_recorded", "received_at", "estimated", "anchored"}, r.Basis) {
			return nil
		}
		var value string
		switch v := r.Value.Value.(type) {
		case bool:
			if r.Value.Kind != "boolean" {
				return nil
			}
			value = strconv.FormatBool(v)
		case string:
			if !slices.Contains([]string{"integer", "decimal", "text"}, r.Value.Kind) {
				return nil
			}
			value = v
		default:
			return nil
		}
		f.AppendRow(r.Event, r.Basis, r.Property, r.Quality, r.Value.Kind, value, r.Unit)
	}
	return f
}
