// Synthetic Docker CLI for the installed build test.
package main

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"strings"
)

var baseBackend string
var archiveHash = strings.Repeat("f", 64)

func main() {
	if exists("archiver-old") {
		archiverID = strings.Repeat("d", 64)
	}
	if exists("archiver-swap") {
		archiverID = strings.Repeat("ab", 32)
	}
	starts, _ := os.ReadFile("started")
	if exists("device-swap") {
		devices[0] = strings.Repeat("1", 64)
	}
	if exists("worker-swap") {
		workers[1] = strings.Repeat("d", 64)
	}
	generation = len(starts)/2 - 1
	if generation > 0 {
		for i := range ids {
			if i != 0 || !exists("old-service") {
				ids[i] = strings.Repeat(fmt.Sprint(3*generation+i+1), 64)
			}
		}
	}
	baseBackend = ids[1]
	if exists("archive") {
		ids[1] = strings.Repeat("0", 64)
		if exists("archive-swap") {
			ids[1] = strings.Repeat("e", 64)
		}
	}
	a := os.Args[1:]
	if exists("simulator") && strings.Join(a, " ") == "--project-name fleetiq-dev-offline --project-directory /offline/local --file /proc/self/fd/3 --file /proc/self/fd/4 --file /proc/self/fd/5 --profile demo-send config --format json" {
		b, e := os.ReadFile("demo-model")
		must(e)
		_, e = os.Stdout.Write(b)
		must(e)
		return
	}
	if exists("simulator") && !(a[0] == "context" || len(a) > 3 && a[0] == "--host" && a[1] == "unix:///fixture.sock" && (a[2] == "info" || a[3] == "ls" || a[2] == "image" && a[3] == "inspect")) {
		must(os.WriteFile("unexpected-demo", nil, 0600))
		os.Exit(1)
	}
	if a[0] == "--project-name" {
		compose(a)
		return
	}
	if slices.Equal(a, []string{"--host", "unix:///fixture.sock", "cp", ids[2] + ":/data/caddy/pki/authorities/local/root.crt", "-"}) {
		b, e := os.ReadFile("public.tar")
		must(e)
		_, e = os.Stdout.Write(b)
		must(e)
		return
	}
	if len(a) > 3 && lifecycle(a[2:]) {
		return
	}
	switch strings.Join(a, " ") {
	case "context show":
		fmt.Println("fixture")
	case "context inspect fixture":
		fmt.Println(`[{"Endpoints":{"docker":{"Host":"unix:///fixture.sock"}}}]`)
	case "--host unix:///fixture.sock info --format {{.OSType}} {{.ID}}":
		if _, e := os.Stat("changed"); e == nil {
			fmt.Println("linux changed")
		} else {
			fmt.Println("linux original")
		}
	default:
		if !slices.Equal(a[:2], []string{"--host", "unix:///fixture.sock"}) {
			os.Exit(1)
		}
		switch a[2] {
		case "buildx":
			home := os.Getenv("HOME")
			if os.Getenv("BUILDX_BUILDER") != "" || os.Getenv("GIT_DIR") != "" || os.Getenv("DOCKER_CONFIG") != home+"/.docker" || os.Getenv("DOCKER_HOST") != a[1] || !strings.HasSuffix(a[9], "/metadata.json") || a[9] != home+"/metadata.json" {
				os.Exit(2)
			}
			f, e := os.OpenFile("calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			must(e)
			_, e = fmt.Fprintln(f, strings.Join(a, " "))
			must(e)
			must(f.Close())
			digit := "a"
			if a[len(a)-1] == ".local/sources/ui" {
				digit = "b"
			}
			id := "sha256:" + strings.Repeat(digit, 64)
			labels := map[string]string{}
			for j, v := range a {
				if v == "--label" {
					k, val, _ := strings.Cut(a[j+1], "=")
					labels[k] = val
				}
			}
			if _, e := os.Stat("dev"); e == nil {
				labels["com.fleetiq.development"] = ""
			}
			if _, e := os.Stat("switch"); e == nil {
				must(os.WriteFile("changed", nil, 0600))
			}
			data, e := json.Marshal(labels)
			must(e)
			must(os.WriteFile(id, data, 0600))
			must(os.WriteFile(a[9], []byte(fmt.Sprintf(`{"containerimage.config.digest":%q}`, id)), 0600))
		case "image":
			if a[3] == "inspect" && strings.HasPrefix(a[4], "ghcr.io/stanimirivanov/fleetiq-simulator@") {
				if exists("switch-demo") {
					must(os.Remove("changed"))
				}
				data, e := os.ReadFile("simulator")
				must(e)
				fmt.Printf("[%s]", data)
				return
			}
			if a[3] != "inspect" {
				os.Exit(1)
			}
			data, e := os.ReadFile(a[4])
			must(e)
			id := a[4]
			if _, e := os.Stat("wrong-id"); e == nil {
				id = "other"
			}
			fmt.Printf(`[{"Id":%q,"Config":{"Labels":%s}}]`, id, data)
		default:
			os.Exit(1)
		}
	}
}
func must(e error) {
	if e != nil {
		panic(e)
	}
}

func exists(path string) bool { _, e := os.Stat(path); return e == nil }

const project = "fleetiq-dev-fresh"
const prefix = "com.docker.compose."

var generation int
var ids = []string{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)}

func output(v any) { b, e := json.Marshal(v); must(e); fmt.Println(string(b)) }
func lifecycle(a []string) bool {
	if slices.Equal(a, []string{"stop", archiverID}) {
		overlayCall("archiver", "s")
		return true
	}
	if slices.Equal(a, []string{"restart", archiverID}) {
		overlayCall("archiver", "r")
		return true
	}
	if a[0] == "stop" && slices.Equal(a[1:], devices) {
		overlayCall("pipeline", "s")
		return true
	}
	if a[0] == "stop" && slices.Equal(a[1:], workers) {
		overlayCall("analytics", "s")
		return true
	}
	if a[0] == "image" && strings.HasPrefix(a[2], "prom/alertmanager:") {
		fmt.Printf(`[{"Id":"sha256:%s"}]`, strings.Repeat("e", 64))
		return true
	}
	if a[1] == "ls" && !exists("started") {
		if exists("foreign") {
			fmt.Println(project + "_database")
		}
		return true
	}
	if a[0] == "image" && strings.HasPrefix(a[2], "postgres:") {
		digit := "c"
		if exists("alternate") {
			digit = "d"
		}
		fmt.Printf(`[{"Id":"sha256:%s"}]`, strings.Repeat(digit, 64))
		return true
	}
	if !exists("started") || a[0] == "image" || a[0] == "info" {
		return false
	}
	if a[0] == "ps" {
		if exists("stopped") {
			if exists("list-error") {
				os.Exit(1)
			}
			if exists("consumer") && a[len(a)-1] == "volume="+project+"_database" {
				fmt.Println(ids[0])
			}
			return true
		}
		if strings.HasPrefix(a[len(a)-1], "volume=") {
			switch a[len(a)-1] {
			case "volume=" + project + "_database":
				fmt.Println(ids[0])
			case "volume=" + project + "_certificates":
				fmt.Println(ids[2])
			default:
				os.Exit(1)
			}
			if exists("consumer") {
				fmt.Println(strings.Repeat("9", 64))
			}
			return true
		}
		fmt.Println(ids[0], ids[1])
		if exists("archiver") {
			fmt.Println(archiverID)
		}
		if exists("pipeline") {
			if !slices.Contains(a, "--all") {
				os.Exit(1)
			}
			fmt.Println(devices[0], devices[1], devices[2])
			if !exists("partial-device") {
				fmt.Println(devices[3])
			}
		}
		if exists("analytics") {
			if !slices.Contains(a, "--all") {
				os.Exit(1)
			}
			fmt.Println(workers[0], workers[1])
			if !exists("partial-workers") {
				fmt.Println(workers[2])
			}
		}
		if !exists("partial") {
			fmt.Println(ids[2])
		}
		if exists("overlay") {
			fmt.Println("extra")
		}
		return true
	}
	if a[1] == "ls" {
		if !slices.Contains(a, "--filter") && exists("router-collision") {
			fmt.Println(project + "_notifications")
		}
		if exists("stopped") && !slices.Contains(a, "--filter") && exists("collision-"+a[0]) {
			fmt.Println(project + "-other")
		}
		if a[0] == "container" {
			return true
		}
		if exists("stopped") && a[0] == "network" && !exists("leftover") {
			return true
		}
		if a[0] == "volume" {
			fmt.Println(project + "_certificates")
		} else {
			fmt.Println(project + "_application")
			if exists("archiver") {
				fmt.Println(project + "_archive-egress")
			}
			if exists("pipeline") {
				fmt.Println(project + "_device-ingress")
			}
			if exists("analytics") {
				fmt.Println(project+"_notifications", project+"_receiver-egress")
			}
		}
		fmt.Println(project + "_database")
		return true
	}
	if a[1] != "inspect" {
		os.Exit(1)
	}
	var vars map[string]string
	b, e := os.ReadFile("vars")
	must(e)
	must(json.Unmarshal(b, &vars))
	l := map[string]string{prefix + "project": project, "com.fleetiq.deploy.owner": vars["FLEETIQ_OWNER"]}
	if exists("foreign") {
		l["com.fleetiq.deploy.owner"] = "foreign"
	}
	key := a[2]
	o := map[string]any{"Labels": l, "Name": key}
	switch a[0] {
	case "network", "volume":
		role := strings.TrimPrefix(key, project+"_")
		l[prefix+a[0]] = role
		if a[0] == "network" {
			o["Id"] = network(role)
			o["Driver"] = "bridge"
			peer := ids[0]
			if role == "application" {
				peer = ids[2]
			}
			members := map[string]struct{}{ids[1]: {}, peer: {}}
			if role == "notifications" || role == "device-ingress" || role == "receiver-egress" {
				members = map[string]struct{}{}
			}
			if role == "archive-egress" {
				members = map[string]struct{}{}
				if exists("archive-intruder") {
					members["foreign"] = struct{}{}
				}
			}
			if runningGroup("archiver") && (role == "database" || role == "archive-egress") {
				members[archiverID] = struct{}{}
			}
			if runningGroup("analytics") {
				for i, roles := range workerRoles {
					if slices.Contains(roles, role) {
						members[workers[i]] = struct{}{}
					}
				}
			}
			if runningGroup("pipeline") {
				if role == "database" {
					for _, id := range devices {
						members[id] = struct{}{}
					}
				}
				if role == "device-ingress" {
					members[devices[3]] = struct{}{}
				}
			}
			if exists("endpoint") {
				members[strings.Repeat("9", 64)] = struct{}{}
			}
			if exists("missing") {
				delete(members, peer)
			}
			o["Containers"] = members
			o["Internal"] = role == "notifications" || role == "database" && !exists("external")
		} else {
			o["Driver"] = "local"
			o["CreatedAt"] = "original"
			o["Mountpoint"] = "/volumes/" + key
			if exists("replaced") {
				o["CreatedAt"] = "later"
			}
		}
	case "container":
		i := slices.Index(ids, key)
		if i < 0 {
			worker(key, l, vars)
			return true
		}
		name := []string{"postgres", "backend", "edge"}[i]
		l[prefix+"service"] = name
		l[prefix+"oneoff"] = "False"
		l[prefix+"config-hash"] = key
		o["Id"] = key
		health := "healthy"
		if exists("unhealthy") {
			health = "starting"
		}
		start := "2026-01-02T03:04:05Z"
		if exists("restarted") {
			start = "2026-01-03T03:04:05Z"
			if calls, _ := os.ReadFile("restarted"); len(calls) > 2 {
				start = "2026-01-06T03:04:05Z"
			}
			if calls, _ := os.ReadFile("restarted"); string(calls) == "rr" {
				start = "2026-01-05T03:04:05Z"
			}
			if i == 2 && exists("drift") {
				start = "2026-01-04T03:04:05Z"
			}
		}
		if i == 1 && exists("archive") {
			start = "2026-01-08T03:04:05Z"
			l[prefix+"config-hash"] = archiveHash
			if exists("archive-hash") {
				l[prefix+"config-hash"] = baseBackend
			}
			if exists("archive-later") {
				start = "2026-01-09T03:04:05Z"
			}
			if exists("archive-start") {
				start = "2026-01-02T03:04:05Z"
			}
		}
		if i == 0 && exists("archive-peer") {
			start = "2026-01-08T03:04:05Z"
		}
		o["State"] = map[string]any{"Running": true, "StartedAt": start, "Health": map[string]string{"Status": health}}
		ref := vars["FLEETIQ_"+strings.ToUpper(name)+"_IMAGE"]
		o["Image"] = ref
		nets := map[string]any{}
		ports := map[string]any{}
		if i != 0 {
			nets[project+"_application"] = map[string]string{"NetworkID": network("application")}
		}
		if i != 2 {
			nets[project+"_database"] = map[string]string{"NetworkID": network("database")}
		}
		var env []string
		var mounts []map[string]any
		bind := func(src, dst string) {
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": src, "Destination": dst})
		}
		volume := func(role, dst string) {
			mounts = append(mounts, map[string]any{"Type": "volume", "Name": project + "_" + role, "Destination": dst, "RW": true})
		}
		root, e := os.Getwd()
		must(e)
		if i != 2 {
			bind(vars["FLEETIQ_DATABASE_PASSWORD_FILE"], "/run/secrets/database_password")
		}
		switch i {
		case 0:
			o["Image"] = "sha256:" + strings.Repeat("c", 64)
			volume("database", "/var/lib/postgresql")
		case 1:
			bind(vars["FLEETIQ_OIDC_SECRET_FILE"], "/run/secrets/oidc_client_secret")
			for _, file := range []string{"backend-entrypoint.sh", "healthcheck.sh"} {
				bind(root+"/local/"+file, "/opt/fleetiq/"+file)
			}
			env = []string{"FLEETIQ_BIND_ADDRESS=0.0.0.0:8080"}
			for _, k := range []string{"FLEETIQ_BROWSER_ORIGIN", "FLEETIQ_OIDC_ISSUER", "FLEETIQ_OIDC_CLIENT_ID", "FLEETIQ_OIDC_IDENTITY_AUTHORITY"} {
				env = append(env, k+"="+vars[k])
			}
			if exists("archive") {
				env = append(env, "FLEETIQ_ARCHIVE_ENDPOINT=https://storage.example/", "FLEETIQ_ARCHIVE_BUCKET=archive", "FLEETIQ_ARCHIVE_REGION=eu")
				bind(root+"/.local/instances/fresh/archive-access-key", "/run/secrets/archive_access_key")
				bind(root+"/.local/instances/fresh/archive-secret-key", "/run/secrets/archive_secret_key")
				if exists("archive-mount") {
					mounts = mounts[:len(mounts)-1]
				}
				if exists("archive-env") {
					env[len(env)-1] = "FLEETIQ_ARCHIVE_REGION=other"
				}
			}
			if exists("oidc") {
				env = env[:4]
			}
		case 2:
			volume("certificates", "/data")
			bind(root+"/local/Caddyfile", "/etc/caddy/Caddyfile")
			ip := "127.0.0.1"
			if exists("exposed") {
				ip = "0.0.0.0"
			}
			ports["8443/tcp"] = []map[string]string{{"HostIp": ip, "HostPort": vars["FLEETIQ_HTTPS_PORT"]}}
		}
		o["Mounts"] = mounts
		o["Config"] = map[string]any{"Labels": l, "Image": ref, "Env": env}
		o["NetworkSettings"] = map[string]any{"Ports": ports, "Networks": nets}
	default:
		os.Exit(1)
	}
	output([]any{o})
	return true
}
func network(role string) string {
	if role == "archive-egress" {
		if exists("egress-swap") {
			return strings.Repeat("c", 64)
		}
		return strings.Repeat("b", 64)
	}
	if role == "device-ingress" {
		if exists("bridge-swap") {
			return strings.Repeat("a", 64)
		}
		return strings.Repeat("f", 64)
	}
	if role == "notifications" {
		return strings.Repeat("e", 64)
	}
	if role == "receiver-egress" {
		if exists("receiver-swap") {
			return strings.Repeat("3", 64)
		}
		return strings.Repeat("2", 64)
	}
	if generation > 0 && !(role == "database" && exists("old-network")) {
		return strings.Repeat(role[:1], 63) + fmt.Sprint(generation)
	}
	return strings.Repeat(role[:1], 64)
}
func compose(a []string) {
	if a[1] != project || os.Getenv("DOCKER_HOST") != "unix:///fixture.sock" {
		os.Exit(1)
	}
	if a[6] == "--file" && strings.HasSuffix(a[7], "/local/archive/compose.yaml") && os.Getenv("FLEETIQ_ARCHIVE_TENANT_ID") == "synthetic-private" {
		switch strings.Join(a[8:], " ") {
		case "config --hash *":
			fmt.Println("postgres", ids[0], "backend", archiveHash, "edge", ids[2], "archive-worker", workers[0])
			return
		case "up --detach --wait --wait-timeout 180 --no-deps --no-build --pull never --no-recreate archive-worker":
			overlayCall("archiver", "u")
			return
		case "up --detach --wait --wait-timeout 180 --no-deps --no-build --pull never --force-recreate backend":
			overlayCall("archive", "u")
			return
		}
	}
	if a[6] == "--file" && strings.HasSuffix(a[7], "/local/pipeline/compose.yaml") {
		if len(a) > 10 && a[8] == "--file" && strings.HasSuffix(a[9], "/local/analytics/compose.yaml") {
			combinedCompose(a[10:])
			return
		}
		pipelineCompose(a[8:])
		return
	}
	if a[6] == "--file" && strings.HasSuffix(a[7], "/local/analytics/compose.yaml") && strings.HasPrefix(os.Getenv("FLEETIQ_ALERTMANAGER_IMAGE"), "prom/alertmanager:") && strings.HasSuffix(os.Getenv("FLEETIQ_ALERTMANAGER_CONFIG_FILE"), "/fresh/alertmanager.yml") {
		if strings.Join(a[8:], " ") == "up --detach --wait --wait-timeout 180 --no-deps --no-build --pull never --no-recreate analytics-worker notification-worker alertmanager" {
			must(os.WriteFile("router", []byte(os.Getenv("FLEETIQ_ALERTMANAGER_IMAGE")), 0600))
			overlayCall("analytics", "u")
			return
		}
		if strings.Join(a[8:], " ") == "config --hash *" {
			fmt.Println("postgres", ids[0], "backend", ids[1], "edge", ids[2], "analytics-worker", strings.Repeat("a", 64), "notification-worker", strings.Repeat("b", 64), "alertmanager", strings.Repeat("c", 64))
			return
		}
	}
	switch strings.Join(a[6:], " ") {
	case "run --rm --no-deps --pull never -T -e FLEETIQ_BOOTSTRAP_ACTOR_ID -e FLEETIQ_BOOTSTRAP_AUTHORITY_ID -e FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT backend bootstrap-platform-operator":
		if os.Getenv("FLEETIQ_BOOTSTRAP_ACTOR_ID") != "synthetic-private-actor" || os.Getenv("FLEETIQ_BOOTSTRAP_AUTHORITY_ID") != "development-oidc" || os.Getenv("FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT") != "synthetic-private-sub" {
			os.Exit(1)
		}
		f, e := os.OpenFile("bootstrapped", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		must(e)
		_, e = f.WriteString("b")
		must(e)
		must(f.Close())
		fmt.Fprintln(os.Stderr, "synthetic-private")
		if exists("already") {
			fmt.Println("platform operator was already bootstrapped")
			return
		}
		fmt.Println("platform operator bootstrapped")
		if exists("lost") {
			os.Exit(1)
		}
	case "down":
		var applied map[string]string
		data, err := os.ReadFile("vars")
		must(err)
		must(json.Unmarshal(data, &applied))
		for key, val := range applied {
			if os.Getenv(key) != val {
				os.Exit(1)
			}
		}
		f, e := os.OpenFile("stopped", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		must(e)
		_, e = f.WriteString("down")
		must(e)
		must(f.Close())
		if exists("lost") {
			os.Exit(1)
		}
	case "restart --no-deps postgres backend edge":
		f, e := os.OpenFile("restarted", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		must(e)
		_, e = f.WriteString("r")
		must(e)
		must(f.Close())
		if exists("lost") {
			os.Exit(1)
		}
	case "config --format json":
		fmt.Println(`{"name":"fleetiq-dev-fresh"}`)
	case "config --hash *":
		fmt.Println("postgres", ids[0], "backend", baseBackend, "edge", ids[2])
	case "up --detach --wait --wait-timeout 180 --no-build --pull never --no-recreate postgres backend edge":
		if exists("stopped") {
			must(os.Remove("stopped"))
		}
		if !exists(".local/instances/fresh/applied-compose.json") {
			os.Exit(1)
		}
		vars := map[string]string{}
		for _, v := range os.Environ() {
			if strings.HasPrefix(v, "FLEETIQ_") {
				k, val, _ := strings.Cut(v, "=")
				vars[k] = val
			}
		}
		data, e := json.Marshal(vars)
		must(e)
		must(os.WriteFile("vars", data, 0600))
		f, e := os.OpenFile("started", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		must(e)
		_, e = f.WriteString("up")
		must(e)
		must(f.Close())
		if exists("lost") {
			os.Exit(1)
		}
	default:
		os.Exit(1)
	}
}

var archiverID = strings.Repeat("9a", 32)
var workers = []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
var workerRoles = [][]string{{"database"}, {"database", "notifications"}, {"notifications", "receiver-egress"}}

func overlayCall(group, effect string) {
	f, e := os.OpenFile(group, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	must(e)
	_, e = f.WriteString(effect)
	must(e)
	must(f.Close())
	if exists("lost") {
		os.Exit(1)
	}
}
func runningGroup(group string) bool {
	if exists(group + "-exited") {
		return false
	}
	b, _ := os.ReadFile(group)
	return strings.HasSuffix(string(b), "u") || strings.HasSuffix(string(b), "r")
}
func worker(key string, l, vars map[string]string) {
	group := "analytics"
	roles := workerRoles
	services := []string{"analytics-worker", "notification-worker", "alertmanager"}
	i := slices.Index(workers, key)
	if key == archiverID {
		group = "archiver"
		roles = [][]string{{"database", "archive-egress"}}
		services = []string{"archive-worker"}
		i = 0
	}
	if i < 0 {
		group = "pipeline"
		roles = [][]string{{"database"}, {"database"}, {"database"}, {"database", "device-ingress"}}
		services = []string{"projection-worker", "replay-worker", "semantic-worker", "tcp-ingestion"}
		i = slices.Index(devices, key)
	}
	l[prefix+"service"] = services[i]
	l[prefix+"oneoff"] = "False"
	l[prefix+"config-hash"] = key
	if group == "analytics" && i == 1 {
		l[prefix+"config-hash"] = strings.Repeat("b", 64)
	}
	if group == "pipeline" && i == 0 {
		l[prefix+"config-hash"] = strings.Repeat("4", 64)
	}
	if group == "archiver" {
		l[prefix+"config-hash"] = workers[0]
	}
	if exists("wrong-worker") {
		l[prefix+"config-hash"] = "wrong"
	}
	nets := map[string]any{}
	for _, role := range roles[i] {
		id := ""
		if runningGroup(group) {
			id = network(role)
		}
		nets[project+"_"+role] = map[string]string{"NetworkID": id}
	}
	status := "exited"
	if runningGroup(group) {
		status = "running"
	}
	health := "healthy"
	if exists("router-unhealthy") {
		health = "unhealthy"
	}
	ref := vars["FLEETIQ_BACKEND_IMAGE"]
	image := ref
	var env []string
	if group == "analytics" && i == 1 {
		env = []string{"FLEETIQ_ALERTMANAGER_URL=http://alertmanager:9093/api/v2/alerts"}
	}
	cwd, e := os.Getwd()
	must(e)
	bind := func(src, dst string) map[string]string {
		return map[string]string{"Type": "bind", "Source": src, "Destination": dst}
	}
	mounts := []map[string]string{bind(vars["FLEETIQ_DATABASE_PASSWORD_FILE"], "/run/secrets/database_password"), bind(cwd+"/local/backend-entrypoint.sh", "/opt/fleetiq/backend-entrypoint.sh")}
	if group == "analytics" && i == 2 {
		b, e := os.ReadFile("router")
		must(e)
		ref = string(b)
		image = "sha256:" + strings.Repeat("e", 64)
		mounts = []map[string]string{bind(cwd+"/.local/instances/fresh/alertmanager.yml", "/etc/alertmanager/alertmanager.yml")}
	}
	if group == "archiver" {
		env = []string{"FLEETIQ_ARCHIVE_ENDPOINT=https://storage.example/", "FLEETIQ_ARCHIVE_BUCKET=archive", "FLEETIQ_ARCHIVE_REGION=eu", "FLEETIQ_ARCHIVE_TENANT_ID=synthetic-private"}
		if exists("tenant-drift") {
			env[3] = "FLEETIQ_ARCHIVE_TENANT_ID=other"
		}
		dir := cwd + "/.local/instances/fresh/"
		mounts = append(mounts, bind(dir+"archive-access-key", "/run/secrets/archive_access_key"), bind(dir+"archive-secret-key", "/run/secrets/archive_secret_key"))
		if exists("key-swap") {
			mounts[3]["Source"] = dir + "archive-access-key"
		}
	}
	if exists("worker-mount") {
		mounts = nil
	}
	calls, e := os.ReadFile(group)
	must(e)
	startDay := 6 + strings.Count(string(calls), "u")
	if group == "archiver" {
		startDay += 2 + strings.Count(string(calls), "r")
	}
	start := fmt.Sprintf("2026-01-%02dT03:04:05Z", startDay)
	if group == "archiver" {
		if exists("stale-start") {
			start = "2026-01-09T03:04:05Z"
		}
		if exists("preparation-stale") {
			start = "2026-01-07T03:04:05Z"
		}
	}
	if i == 0 && exists(group+"-pre-base") {
		start = "2025-01-01T00:00:00Z"
	}
	if exists(group + "-restart") {
		start = "2026-01-27T03:04:05Z"
	}

	var saved, current map[string]any
	if exists("saved-port") && (group == "pipeline" || group == "archiver" || i == 2) {
		saved = map[string]any{"8080/tcp": []map[string]string{{"HostIp": "0.0.0.0", "HostPort": "29000"}}}
	}
	if group == "pipeline" && i == 3 {
		env, saved, current = deviceListener()
	}
	if group == "pipeline" && runningGroup(group) {
		if current == nil {
			current = map[string]any{}
		}
		current["8080/tcp"] = nil
		if exists("extra-port") {
			current["8080/tcp"] = []map[string]string{{"HostIp": "127.0.0.1", "HostPort": "29000"}}
		}
	}
	output([]any{map[string]any{"Id": key, "Image": image, "Mounts": mounts, "Config": map[string]any{"Labels": l, "Image": ref, "Env": env, "Cmd": []string{services[i]}, "User": "10001:10001", "Entrypoint": []string{"/bin/bash", "/opt/fleetiq/backend-entrypoint.sh"}}, "State": map[string]any{"Running": runningGroup(group), "Status": status, "StartedAt": start, "Health": map[string]string{"Status": health}}, "HostConfig": map[string]any{"PortBindings": saved, "PublishAllPorts": exists("publish-all")}, "NetworkSettings": map[string]any{"Networks": nets, "Ports": current}}})
}

var devices = []string{strings.Repeat("4", 64), strings.Repeat("5", 64), strings.Repeat("6", 64), strings.Repeat("0", 64)}

func pipelineCompose(args []string) {
	switch strings.Join(args, " ") {
	case "config --hash *":
		fmt.Println("postgres", ids[0], "backend", ids[1], "edge", ids[2], "projection-worker", devices[0], "replay-worker", devices[1], "semantic-worker", devices[2], "tcp-ingestion", devices[3])
	case "up --detach --wait --wait-timeout 180 --no-deps --no-build --pull never --no-recreate projection-worker replay-worker semantic-worker tcp-ingestion":
		if os.Getenv("FLEETIQ_TCP_PORT") != "55027" || os.Getenv("FLEETIQ_TCP_TENANT_ID") != "synthetic-private" || os.Getenv("FLEETIQ_TCP_PACKAGE_ID") != "vendor.a" {
			os.Exit(1)
		}
		overlayCall("pipeline", "u")
	default:
		os.Exit(1)
	}
}
func deviceListener() (env []string, saved, current map[string]any) {
	env = []string{"FLEETIQ_TCP_BIND_ADDRESS=0.0.0.0:55027", "FLEETIQ_TCP_IDENTITY_POLICY=registered-identifiers", "FLEETIQ_TCP_TENANT_ID=synthetic-private", "FLEETIQ_TCP_CHANNEL_ID=tcp", "FLEETIQ_TCP_PACKAGE_ID=vendor.a", "FLEETIQ_TCP_PACKAGE_VERSION=1"}
	if exists("channel") {
		env[3] = "FLEETIQ_TCP_CHANNEL_ID=changed"
	}
	binding := func(public bool) map[string]any {
		ip := "127.0.0.1"
		if public {
			ip = "0.0.0.0"
		}
		return map[string]any{"55027/tcp": []map[string]string{{"HostIp": ip, "HostPort": "55027"}}}
	}
	saved = binding(exists("public"))
	if runningGroup("pipeline") {
		current = binding(exists("published"))
	}
	return
}

func combinedCompose(args []string) {
	switch strings.Join(args, " ") {
	case "config --hash *":
		fmt.Println("postgres", ids[0], "backend", ids[1], "edge", ids[2], "projection-worker", devices[0], "replay-worker", devices[1], "semantic-worker", devices[2], "tcp-ingestion", devices[3], "analytics-worker", workers[0], "notification-worker", workers[1], "alertmanager", workers[2])
	case "up --detach --wait --wait-timeout 180 --no-deps --no-build --pull never --no-recreate analytics-worker notification-worker alertmanager projection-worker replay-worker semantic-worker tcp-ingestion":
		if os.Getenv("FLEETIQ_TCP_PORT") != "55027" || os.Getenv("FLEETIQ_TCP_PACKAGE_ID") != "vendor.a" || !strings.HasSuffix(os.Getenv("FLEETIQ_ALERTMANAGER_CONFIG_FILE"), "/fresh/alertmanager.yml") {
			os.Exit(1)
		}
		must(os.WriteFile("router", []byte(os.Getenv("FLEETIQ_ALERTMANAGER_IMAGE")), 0600))
		for _, name := range []string{"analytics", "pipeline"} {
			if !runningGroup(name) {
				b, _ := os.ReadFile(name)
				must(os.WriteFile(name, append(b, 'u'), 0600))
			}
		}
		overlayCall("combined", "u")
	default:
		os.Exit(1)
	}
}
