package restart

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type overlaySelection struct {
	Router, RouterID, Backend, File string
	Hashes                          []string
	Port                            string `json:",omitzero"`
	Channel                         string `json:",omitzero"`
}
type membership struct {
	IDs      []string
	Networks [2]string
	Device   string `json:",omitzero"`
	Starts   []time.Time
	Running  []bool
}
type overlayInspection struct {
	group   overlayGroup
	applied bool
	unready bool
	base    [5]string
	overlaySelection
	membership
}

// Subtract only independently verified overlay members. The base inspection
// still requires exactly its original three containers and exclusive endpoints.
func (a *overlayInspection) partition(s *site, ids []string, project, owner string, nets map[string]string, endpoints map[string]map[string]struct{}, inspect func(string, string) object) ([]string, error) {
	var base []string
	n := len(a.group.services)
	if len(a.Hashes) != n {
		return nil, refused
	}
	for i, role := range a.group.networks {
		if role == "device-ingress" && a.group.combined() {
			a.Device = nets[project+"_"+role]
		} else {
			a.Networks[i] = nets[project+"_"+role]
		}
	}
	for _, cid := range ids {
		if !digest.MatchString(cid) {
			return nil, refused
		}
		if slices.Contains(a.base[:3], cid) {
			base = append(base, cid)
			continue
		}
		r := inspect("container", cid)
		l := r.Config.Labels
		i := slices.Index(a.group.services, l[prefix+"service"])
		if i < 0 || a.IDs[i] != "" || r.ID != cid || !l.owned(project, owner) || l[prefix+"oneoff"] != "False" || l[prefix+"config-hash"] != a.Hashes[i] || r.State.Paused || r.State.Restarting || r.State.StartedAt.IsZero() {
			return nil, refused
		}
		if r.State.Running && r.State.Status != "running" || !r.State.Running && r.State.Status != "exited" {
			return nil, refused
		}
		if a.group.services[i] == routerService && r.State.Running && r.State.Health.Status != "healthy" {
			a.unready = true
		}
		a.IDs[i], a.Starts[i], a.Running[i] = cid, r.State.StartedAt, r.State.Running
		roles := serviceNetworks[a.group.services[i]]
		if len(r.NetworkSettings.Networks) != len(roles) {
			return nil, refused
		}
		for _, role := range roles {
			key := project + "_" + role
			n, ok := r.NetworkSettings.Networks[key]
			_, attached := endpoints[key][cid]
			if !ok || attached != r.State.Running || n.NetworkID != nets[key] && (attached || n.NetworkID != "") {
				return nil, refused
			}
			delete(endpoints[key], cid)
		}
		if !a.matches(s, r, i) {
			return nil, refused
		}
	}
	for _, role := range a.group.networks {
		key := project + "_" + role
		delete(nets, key)
		if len(endpoints[key]) != 0 {
			return nil, refused
		}
	}
	return base, nil
}

func (a *overlayInspection) matches(s *site, r object, i int) bool {
	// Stopped containers keep their publication policy even without active ports.
	if r.HostConfig.PublishAllPorts || (!slices.Contains(pipelineGroup.services, a.group.services[i]) && len(r.HostConfig.PortBindings) != 0) {
		return false
	}
	if slices.Contains(pipelineGroup.services, a.group.services[i]) {
		if !a.pipelineMatches(r, i) {
			return false
		}
	} else {
		for _, bindings := range r.NetworkSettings.Ports {
			if len(bindings) != 0 {
				return false
			}
		}
		if a.group.journal == archiveJournal {
			if !s.archive.workerMatches(r) {
				return false
			}
		} else {
			wantURL := a.group.services[i] == notificationService
			for _, v := range r.Config.Env {
				if wantURL && v == "FLEETIQ_ALERTMANAGER_URL=http://alertmanager:9093/api/v2/alerts" {
					wantURL = false
					continue
				}
				if strings.HasPrefix(v, "FLEETIQ_") || strings.HasPrefix(v, "DATABASE_URL=") {
					return false
				}
			}
			if wantURL {
				return false
			}
		}
	}
	binds := map[string]string{"/run/secrets/database_password": filepath.Join(s.dir, "database-password"), "/opt/fleetiq/backend-entrypoint.sh": filepath.Join(s.root, "local/backend-entrypoint.sh")}
	tmp := "/tmp"
	if a.group.journal == archiveJournal {
		binds["/run/secrets/archive_access_key"] = filepath.Join(s.dir, accessFile)
		binds["/run/secrets/archive_secret_key"] = filepath.Join(s.dir, secretFile)
	}
	if a.group.services[i] == routerService {
		if r.Config.Image != a.Router || r.Image != a.RouterID {
			return false
		}
		binds = map[string]string{"/etc/alertmanager/alertmanager.yml": filepath.Join(s.dir, routerFile)}
		tmp = "/alertmanager"
	} else if r.Config.Image != a.Backend || r.Image != a.Backend {
		return false
	}
	for _, m := range r.Mounts {
		if m.Type == "tmpfs" && m.Destination == tmp {
			continue
		}
		if m.Type != "bind" || m.RW || m.Source == "" || binds[m.Destination] != m.Source {
			return false
		}
		delete(binds, m.Destination)
	}
	return len(binds) == 0
}

// Size the empty observation too, preserving the original three-element
// arrays in analytics approvals written before the pipeline was added.
func emptyMembership(n int) membership {
	return membership{IDs: make([]string, n), Starts: make([]time.Time, n), Running: make([]bool, n)}
}
