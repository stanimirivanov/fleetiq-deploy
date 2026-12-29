package restart

import (
	"context"
	"encoding/json/v2"
	"github.com/stanimirivanov/deployment-primitives/durable"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	pipelineFile    = "pipeline.json"
	pipelineJournal = "pipeline-state.json"
)

type pipelineConfig struct {
	Policy  string `json:"identityPolicy"`
	Port    int    `json:"port"`
	Tenant  string `json:"tenantId"`
	Channel string `json:"channelId"`
	Package string `json:"packageId"`
	Version string `json:"packageVersion"`
}

var routeIdentifier = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")

func (u startup) pipelineSelection(ctx context.Context, p startupPlan) (overlaySelection, error) {
	raw, e := durable.Read(u.instanceLock, pipelineFile, 4096)
	var c pipelineConfig
	if e != nil || json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil || c.Policy != "registered-identifiers" || c.Port < 1024 || c.Port > 65535 || c.Port == p.Config.Port {
		return overlaySelection{}, overlayRefused
	}
	for _, v := range []string{c.Tenant, c.Channel, c.Package, c.Version} {
		if !routeIdentifier.MatchString(v) {
			return overlaySelection{}, overlayRefused
		}
	}
	env := []string{"FLEETIQ_TCP_BIND_ADDRESS=0.0.0.0:55027", "FLEETIQ_TCP_IDENTITY_POLICY=" + c.Policy, "FLEETIQ_TCP_TENANT_ID=" + c.Tenant, "FLEETIQ_TCP_CHANNEL_ID=" + c.Channel, "FLEETIQ_TCP_PACKAGE_ID=" + c.Package, "FLEETIQ_TCP_PACKAGE_VERSION=" + c.Version}
	port := strconv.Itoa(c.Port)
	u.env = append(u.env, "FLEETIQ_TCP_PORT="+port)
	u.env = append(u.env, env[1:]...)
	hashes, e := u.overlayHashes(ctx, groupFor("pipeline-up"))
	return overlaySelection{Backend: p.Images.Backend, Hashes: hashes, Port: port, Channel: channelDigest(env)}, e
}

func channelDigest(env []string) string {
	slices.Sort(env)
	raw, _ := json.Marshal(env)
	return sum(raw)
}

type portBindings = map[string][]struct{ HostIp, HostPort string }

// Docker drops active publications when stopped. Check the persisted
// publication independently before allowing a stopped listener to resume.
func (a *overlayInspection) pipelineMatches(r object, i int) bool {
	listener := a.group.services[i] == "tcp-ingestion"
	if r.HostConfig.PublishAllPorts {
		return false
	}
	// EXPOSE 8080 in the backend image can produce an empty active entry.
	valid := func(ports portBindings, want, active bool) bool {
		found := false
		for key, b := range ports {
			if active && len(b) == 0 {
				continue
			}
			if key != "55027/tcp" || len(b) != 1 || b[0].HostIp != "127.0.0.1" || b[0].HostPort != a.Port {
				return false
			}
			found = true
		}
		return found == want
	}
	if !valid(r.HostConfig.PortBindings, listener, false) || !valid(r.NetworkSettings.Ports, listener && r.State.Running, true) {
		return false
	}
	var env []string
	for _, v := range r.Config.Env {
		if strings.HasPrefix(v, "FLEETIQ_") || strings.HasPrefix(v, "DATABASE_URL=") {
			env = append(env, v)
		}
	}
	if !listener {
		return len(env) == 0
	}
	return len(env) == 6 && channelDigest(env) == a.Channel
}
