package restart

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var analyticsServices = [3]string{"analytics-worker", "notification-worker", "alertmanager"}

type analyticsSelection struct {
	Router, RouterID, Backend, File string
	Hashes                          [3]string
}
type membership struct {
	IDs      [3]string
	Networks [2]string
	Starts   [3]time.Time
	Running  [3]bool
}
type analyticsInspection struct {
	applied bool
	unready bool
	base    [5]string
	analyticsSelection
	membership
}

// Subtract only independently verified overlay members. The base inspection
// still requires exactly its original three containers and exclusive endpoints.
func (a *analyticsInspection) partition(s *site, ids []string, project, owner string, nets map[string]string, endpoints map[string]map[string]struct{}, inspect func(string, string) object) ([]string, error) {
	var base []string
	a.Networks = [2]string{nets[project+"_notifications"], nets[project+"_receiver-egress"]}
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
		i := slices.Index(analyticsServices[:], l[prefix+"service"])
		if i < 0 || a.IDs[i] != "" || r.ID != cid || !l.owned(project, owner) || l[prefix+"oneoff"] != "False" || l[prefix+"config-hash"] != a.Hashes[i] || r.State.Paused || r.State.Restarting || r.State.StartedAt.IsZero() {
			return nil, refused
		}
		if r.State.Running && r.State.Status != "running" || !r.State.Running && r.State.Status != "exited" {
			return nil, refused
		}
		if i == 2 && r.State.Running && r.State.Health.Status != "healthy" {
			a.unready = true
		}
		a.IDs[i], a.Starts[i], a.Running[i] = cid, r.State.StartedAt, r.State.Running
		roles := [][]string{{"database"}, {"database", "notifications"}, {"notifications", "receiver-egress"}}[i]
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
	delete(nets, project+"_notifications")
	delete(nets, project+"_receiver-egress")
	if len(endpoints[project+"_notifications"]) != 0 || len(endpoints[project+"_receiver-egress"]) != 0 {
		return nil, refused
	}
	return base, nil
}

func (a *analyticsInspection) matches(s *site, r object, i int) bool {
	for _, bindings := range r.NetworkSettings.Ports {
		if len(bindings) != 0 {
			return false
		}
	}
	wantURL := i == 1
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
	binds := map[string]string{"/run/secrets/database_password": filepath.Join(s.dir, "database-password"), "/opt/fleetiq/backend-entrypoint.sh": filepath.Join(s.root, "local/backend-entrypoint.sh")}
	tmp := "/tmp"
	if i == 2 {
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
