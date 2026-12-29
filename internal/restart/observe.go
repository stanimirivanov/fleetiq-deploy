package restart

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const prefix = "com.docker.compose."

type labels map[string]string

func (l labels) owned(project, owner string) bool {
	return l[prefix+"project"] == project && l["com.fleetiq.deploy.owner"] == owner
}

type mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}

type object struct {
	Containers                                     map[string]struct{}
	Internal                                       bool
	ID, Name, CreatedAt, Mountpoint, Driver, Image string
	Labels                                         labels
	Config                                         struct {
		Labels          labels
		Image           string
		Env             []string
		Cmd, Entrypoint []string
		User            string
	}
	State struct {
		Running, Paused, Restarting bool
		Status                      string
		StartedAt                   time.Time
		Health                      struct{ Status string }
	}
	Mounts     []mount
	HostConfig struct {
		PortBindings    portBindings
		PublishAllPorts bool
	}
	NetworkSettings struct {
		Networks map[string]struct{ NetworkID string }
		Ports    map[string][]struct{ HostIp, HostPort string }
	}
}

func decode(raw []byte, dst any) bool {
	return json.Unmarshal(raw, dst, json.MatchCaseInsensitiveNames(true)) == nil
}

func (s *site) observe(ctx context.Context) (snapshot, error) {
	var snap snapshot
	p, e := s.load()
	if e != nil {
		return snap, refused
	}
	var postgresID string
	if s.startupEvidence != nil {
		postgresID = s.startupEvidence.Plan.PostgresID
	}
	snap, e = s.inspectBase(ctx, p, postgresID, restarting)
	if e != nil {
		return snap, e
	}
	if !s.ready(ctx, fmt.Sprint(p.Config.Port), p.CA) {
		return snap, refused
	}
	return snap, nil
}

type inspection int

const (
	running inspection = iota
	restarting
	stopping
)

func (s *site) inspectBase(ctx context.Context, p selection, postgresID string, mode inspection) (snapshot, error) {
	var snap snapshot
	o := p.Owner
	target, e := s.dockerTarget(ctx, o.Context)
	if e != nil || target.Context != o.Context || target.Daemon != o.Daemon {
		return snap, refused
	}
	host := target.Host
	run := func(args ...string) string { return s.dock(ctx, append([]string{"--host", host}, args...)...) }
	hashes, e := s.render(ctx, p, host)
	if e != nil {
		return snap, refused
	}
	project := "fleetiq-dev-" + s.name
	if a := s.archive; a != nil {
		s.env = append(s.env, a.storage...)
		s.env = append(s.env, "FLEETIQ_ARCHIVE_TENANT_ID="+a.tenant, "FLEETIQ_ARCHIVE_ACCESS_KEY_FILE="+filepath.Join(s.dir, accessFile), "FLEETIQ_ARCHIVE_SECRET_KEY_FILE="+filepath.Join(s.dir, secretFile))
		if s.startupEvidence == nil || s.archiveHashes(ctx, hashes) != nil {
			return snap, refused
		}
	}
	filter := "label=" + prefix + "project=" + project
	inspect := func(kind, name string) object {
		var objects []object
		if !decode([]byte(run(kind, "inspect", name)), &objects) || len(objects) != 1 {
			return object{}
		}
		return objects[0]
	}
	identity := []any{p, host}
	networks := map[string]string{}
	endpoints := map[string]map[string]struct{}{}
	serviceIDs := map[string]string{}
	for _, kind := range []string{"volume", "network"} {
		names := strings.Fields(run(kind, "ls", "--filter", filter, "--format", "{{.Name}}"))
		slices.Sort(names)
		expected := []string{project + "_certificates", project + "_database"}
		if kind == "network" {
			expected[0] = project + "_application"
		}
		if kind == "network" && s.overlayScope != nil && s.overlayScope.applied {
			for _, role := range s.overlayScope.group.networks {
				expected = append(expected, project+"_"+role)
			}
			slices.Sort(expected)
		}
		if !slices.Equal(names, expected) {
			return snap, refused
		}
		for _, name := range names {
			r := inspect(kind, name)
			if r.Name != name || !r.Labels.owned(project, o.ID) || r.Labels[prefix+kind] != strings.TrimPrefix(name, project+"_") {
				return snap, refused
			}
			if kind == "network" {
				if !digest.MatchString(r.ID) || r.Internal != (name == project+"_database" || name == project+"_notifications") {
					return snap, refused
				}
				networks[name] = r.ID
				if r.Driver != "bridge" {
					return snap, refused
				}
				endpoints[name] = r.Containers
				if name == project+"_archive-egress" || name == project+"_notifications" || name == project+"_receiver-egress" || name == project+"_device-ingress" {
					continue
				}
			} else if r.Driver != "local" || r.Mountpoint == "" || r.CreatedAt == "" {
				return snap, refused
			}
			identity = append(identity, r.ID, r.CreatedAt, r.Mountpoint)
			if kind == "volume" {
				snap.Volumes += volumeProof(r)
			}
		}
	}
	ids := strings.Fields(run("ps", "--all", "--quiet", "--no-trunc", "--filter", filter))
	if a := s.overlayScope; a != nil && a.applied {
		if len(ids) != 3+len(a.group.services) {
			return snap, refused
		}
		ids, e = a.partition(s, ids, project, o.ID, networks, endpoints, inspect)
		if e != nil {
			return snap, e
		}
	}
	if len(ids) != 3 {
		return snap, refused
	}
	// Preserve the startup digest's ordering. Only the verified replacement
	// occupies the old backend slot. Network checks still use actual IDs.
	if a := s.archive; a != nil && a.applied {
		old := s.startupEvidence.Original.Resources
		if !slices.Contains(ids, old[0]) || !slices.Contains(ids, old[2]) || slices.Contains(ids, old[1]) {
			return snap, refused
		}
		for i, cid := range ids {
			if cid != old[0] && cid != old[2] {
				if s.used[cid] {
					return snap, refused
				}
				a.backend = cid
				ids[i] = old[1]
			}
		}
	}
	slices.Sort(ids)
	services := []string{"postgres", "backend", "edge"}
	for _, original := range ids {
		cid := original
		if a := s.archive; a != nil && a.applied && original == s.startupEvidence.Original.Resources[1] {
			cid = a.backend
		}
		if !digest.MatchString(cid) {
			return snap, refused
		}
		r := inspect("container", cid)
		l := r.Config.Labels
		name := l[prefix+"service"]
		wantHash := hashes[name]
		if cid != original {
			if name != "backend" || r.HostConfig.PublishAllPorts || len(r.HostConfig.PortBindings) != 0 {
				return snap, refused
			}
			wantHash = s.archive.hash
		}
		i := slices.Index(services, name)
		if i < 0 ||
			!snap.Starts[i].IsZero() ||
			r.ID != cid ||
			!l.owned(project, o.ID) ||
			hashes[name] == "" ||
			l[prefix+"config-hash"] != wantHash ||
			l[prefix+"oneoff"] != "False" ||
			!r.State.Running ||
			r.State.Paused ||
			r.State.Restarting ||
			r.State.StartedAt.IsZero() {
			return snap, refused
		}
		if mode != stopping && r.State.Health.Status == "starting" {
			return snap, starting
		}
		if mode != stopping && r.State.Health.Status != "healthy" {
			return snap, refused
		}
		snap.Starts[i] = r.State.StartedAt
		serviceIDs[name] = cid
		ref := []string{p.Lock.Images.Postgres, p.Images.Backend, p.Images.Edge}[i]
		image := inspect("image", ref)
		if i == 0 && postgresID != "" && r.Image != postgresID || !imageID.MatchString(r.Image) || image.ID != r.Image || r.Config.Image != ref {
			return snap, refused
		}
		if i > 0 {
			source := []source{p.Lock.Sources.Platform, p.Lock.Sources.UX}[i-1]
			if !image.reviewedImage(ref, source, p.Images.Packaging) {
				return snap, refused
			}
		}
		if !s.matches(r, name, networks, project, fmt.Sprint(p.Config.Port)) {
			return snap, refused
		}
		identity = append(identity, original, name, r.Image, hashes[name])
	}
	// Project filters cannot see unrelated containers attached to owned resources.
	for role, peer := range map[string]string{"application": "edge", "database": "postgres"} {
		members := endpoints[project+"_"+role]
		if len(members) != 2 {
			return snap, refused
		}
		for _, service := range []string{"backend", peer} {
			if _, ok := members[serviceIDs[service]]; !ok {
				return snap, refused
			}
		}
	}
	for role, consumer := range map[string]string{"certificates": "edge", "database": "postgres"} {
		if run("ps", "--all", "--quiet", "--no-trunc", "--filter", "volume="+project+"_"+role) != serviceIDs[consumer] {
			return snap, refused
		}
	}
	if mode == restarting && s.startupEvidence != nil {
		// Every overlay starts against a ready base. Check actual starts,
		// including the replacement backend before archive normalization.
		if scope := s.overlayScope; scope != nil && scope.applied {
			latest := slices.MaxFunc(snap.Starts[:], time.Time.Compare)
			for _, start := range scope.Starts {
				if !start.After(latest) {
					return snap, refused
				}
			}
		}
		// Startup precedes CA export. Compare its exact identity, then bind
		// the public CA separately in the existing restart approval.
		base := p
		base.CA = nil
		identity[0] = base
		raw, err := json.Marshal(identity, json.Deterministic(true))
		if err != nil || sum(raw) != s.startupEvidence.Original.Identity {
			return snap, refused
		}
		for i, start := range snap.Starts {
			if start.Before(s.startupEvidence.Original.Starts[i]) {
				return snap, refused
			}
		}
		identity[0] = p
	}
	raw, e := json.Marshal(identity, json.Deterministic(true))
	if e != nil {
		return snap, refused
	}
	snap.Identity = sum(raw)
	snap.Target = fmt.Sprintf("%s context=%s daemon=%s https://localhost:%d applied=%s ca=%s", project, o.Context, sum([]byte(o.Daemon)), p.Config.Port, sum(raw), sum(p.CA))
	if mode != restarting {
		snap.Resources = [5]string{serviceIDs["postgres"], serviceIDs["backend"], serviceIDs["edge"], networks[project+"_application"], networks[project+"_database"]}
		snap.Target = project
		snap.edgeID = serviceIDs["edge"]
	}
	return snap, nil
}

func (s *site) matches(r object, name string, networks map[string]string, project, port string) bool {
	for key, id := range networks {
		want := name == "backend" || name == "edge" && key == project+"_application" || name == "postgres" && key == project+"_database"
		n, ok := r.NetworkSettings.Networks[key]
		if ok != want || ok && n.NetworkID != id {
			return false
		}
	}
	if len(r.NetworkSettings.Networks) != map[string]int{"postgres": 1, "edge": 1, "backend": 2}[name] {
		return false
	}
	published := false
	for key, bindings := range r.NetworkSettings.Ports {
		if len(bindings) == 0 {
			continue
		}
		if name != "edge" || key != "8443/tcp" || len(bindings) != 1 || bindings[0].HostIp != "127.0.0.1" || bindings[0].HostPort != port {
			return false
		}
		published = true
	}
	if published != (name == "edge") {
		return false
	}
	seen := map[string]bool{}
	for _, entry := range r.Config.Env {
		key, _, _ := strings.Cut(entry, "=")
		if key == "DATABASE_URL" {
			return false
		}
		if !strings.HasPrefix(key, "FLEETIQ_") {
			continue
		}
		if name != "backend" || seen[key] {
			return false
		}
		seen[key] = true
	}
	wantEnv := 5
	if a := s.archive; a != nil && a.applied && name == "backend" {
		wantEnv += len(a.storage)
		for _, v := range a.storage {
			if !slices.Contains(r.Config.Env, v) {
				return false
			}
		}
	}
	if name == "backend" && (len(seen) != wantEnv || !slices.Contains(r.Config.Env, "FLEETIQ_BIND_ADDRESS=0.0.0.0:8080")) {
		return false
	}
	if name == "backend" {
		for _, v := range s.env {
			if strings.HasPrefix(v, "FLEETIQ_OIDC_") && !strings.HasPrefix(v, "FLEETIQ_OIDC_SECRET_FILE=") || strings.HasPrefix(v, "FLEETIQ_BROWSER_ORIGIN=") {
				if !slices.Contains(r.Config.Env, v) {
					return false
				}
			}
		}
	}
	mounts := map[string]string{}
	if name != "edge" {
		mounts["/run/secrets/database_password"] = filepath.Join(s.dir, "database-password")
	}
	switch name {
	case "postgres":
		mounts["/var/lib/postgresql"] = project + "_database"
	case "backend":
		if s.archive != nil && s.archive.applied {
			mounts["/run/secrets/archive_access_key"] = filepath.Join(s.dir, accessFile)
			mounts["/run/secrets/archive_secret_key"] = filepath.Join(s.dir, secretFile)
		}
		mounts["/run/secrets/oidc_client_secret"] = filepath.Join(s.dir, "oidc-client-secret")
		for _, file := range []string{"backend-entrypoint.sh", "healthcheck.sh"} {
			mounts["/opt/fleetiq/"+file] = filepath.Join(s.root, "local", file)
		}
	case "edge":
		mounts["/data"] = project + "_certificates"
		mounts["/etc/caddy/Caddyfile"] = filepath.Join(s.root, "local/Caddyfile")
	}
	for _, m := range r.Mounts {
		if m.Type == "tmpfs" && (m.Destination == "/tmp" && name != "postgres" || m.Destination == "/config" && name == "edge") {
			continue
		}
		expected, ok := mounts[m.Destination]
		if !ok {
			return false
		}
		if filepath.IsAbs(expected) {
			if m.Type != "bind" || m.Source != expected || m.RW {
				return false
			}
		} else if m.Type != "volume" || m.Name != expected || !m.RW {
			return false
		}
		delete(mounts, m.Destination)
	}
	return len(mounts) == 0
}

type dockerIdentity struct{ Context, Host, Daemon string }

func (s *site) dock(ctx context.Context, args ...string) string {
	b, e := s.call(ctx, s.docker, nil, args...)
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *site) dockerTarget(ctx context.Context, expected string) (dockerIdentity, error) {
	var target dockerIdentity
	name := s.dock(ctx, "context", "show")
	if (expected != "" && name != expected) || !id.MatchString(name) || strings.HasPrefix(name, "-") {
		return target, refused
	}
	var contexts []struct {
		Endpoints map[string]struct{ Host string }
	}
	if !decode([]byte(s.dock(ctx, "context", "inspect", name)), &contexts) || len(contexts) != 1 {
		return target, refused
	}
	host := contexts[0].Endpoints["docker"].Host
	socket := strings.TrimPrefix(host, "unix://")
	if socket == host || !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || socket == "/" || strings.ContainsAny(socket, "?#\r\n") {
		return target, refused
	}

	info := s.dock(ctx, "--host", host, "info", "--format", "{{.OSType}} {{.ID}}")
	daemon, ok := strings.CutPrefix(info, "linux ")
	if !ok || !id.MatchString(daemon) {
		return target, refused
	}
	return dockerIdentity{name, host, daemon}, nil
}

func (image object) reviewedImage(ref string, pin source, packaging string) bool {
	lab := image.Config.Labels
	_, dev := lab["com.fleetiq.development"]
	return !dev && imageID.MatchString(ref) && image.ID == ref &&
		lab["org.opencontainers.image.revision"] == pin.Commit &&
		lab["org.opencontainers.image.source"] == pin.Repository &&
		lab["com.fleetiq.deploy.packaging"] == packaging
}
