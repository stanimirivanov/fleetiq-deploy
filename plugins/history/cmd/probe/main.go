// Command probe drives the built executable through the Grafana plugin protocol.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/grpcplugin"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
)

func main() {
	if !probe() {
		fmt.Fprintln(os.Stderr, "Plugin integration failed")
		os.Exit(1)
	}
}

func probe() bool {
	var input struct {
		Directory string
		Viewer    string
		Model     json.RawMessage
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, 8192)).Decode(&input) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join("target", "fleetiq-history-datasource", "gpx_history_linux_amd64"))
	cmd.Env = []string{"FLEETIQ_HISTORY_SOCKET_DIR=" + input.Directory, "TMPDIR=" + input.Directory}
	client := plugin.NewClient(&plugin.ClientConfig{
		HandshakeConfig: plugin.HandshakeConfig{
			ProtocolVersion:  grpcplugin.ProtocolVersion,
			MagicCookieKey:   grpcplugin.MagicCookieKey,
			MagicCookieValue: grpcplugin.MagicCookieValue,
		},
		Cmd: cmd, SkipHostEnv: true, AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
		Plugins: plugin.PluginSet{"data": &grpcplugin.DataGRPCPlugin{}},
		Logger:  hclog.NewNullLogger(), StartTimeout: 10 * time.Second,
	})
	defer client.Kill()
	rpc, err := client.Client()
	if err != nil {
		return false
	}
	service, err := rpc.Dispense("data")
	if err != nil {
		return false
	}
	const id = "fleetiq-history-datasource"
	request := &backend.QueryDataRequest{PluginContext: backend.PluginContext{
		OrgID: 1, PluginID: id, User: &backend.User{Login: input.Viewer, Role: "Viewer"},
		DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{Type: id, UID: "fleetiq-history"},
	},
		Queries: []backend.DataQuery{{RefID: "A", JSON: input.Model}}}
	for attempt := 0; attempt < 2; attempt++ {
		reply, err := service.(grpcplugin.DataClient).QueryData(ctx, backend.ToProto().QueryDataRequest(request))
		if err != nil {
			return false
		}
		result, err := backend.FromProto().QueryDataResponse(reply)
		if err != nil {
			return false
		}
		d := result.Responses["A"]
		if attempt == 1 {
			return d.Error != nil && len(d.Frames) == 0
		}
		if d.Error != nil || len(d.Frames) != 1 || d.Frames[0].Rows() != 2 {
			return false
		}
		fields := d.Frames[0].Fields
		if len(fields) != 7 || fields[5].At(0) != "9007199254740993" || fields[5].At(1) != "73.100" || fields[3].At(1) != "uncertain" || fields[1].At(0) != "device_recorded" {
			return false
		}
	}
	return false
}
