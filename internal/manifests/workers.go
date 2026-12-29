package manifests

import (
	"errors"
	"maps"
	"reflect"

	data "github.com/stanimirivanov/fleetiq-deploy"
)

var workerResources = map[string][4]string{
	"ingest-tcp":          {"100m", "256Mi", "1", "512Mi"},
	"replay-worker":       {"100m", "256Mi", "1", "512Mi"},
	"semantic-worker":     {"50m", "128Mi", "1", "256Mi"},
	"project-current":     {"50m", "128Mi", "1", "256Mi"},
	"analytics-worker":    {"50m", "64Mi", "250m", "128Mi"},
	"notification-worker": {"25m", "64Mi", "250m", "128Mi"},
	"alertmanager":        {"25m", "64Mi", "250m", "128Mi"},
	"archive-worker":      {"50m", "128Mi", "1", "256Mi"},
}

func workerEnv(role string) []any {
	env := []any{dbEnv(role)}
	add := func(kind, source, key string) {
		ref := Document{"name": source, "key": key}
		if key == "FLEETIQ_TCP_IDENTIFIER_AUTHORITY" {
			ref["optional"] = true
		}
		env = append(env, Document{"name": key, "valueFrom": Document{kind: ref}})
	}
	switch role {
	case "notification-worker":
		env = append(env, Document{"name": "FLEETIQ_ALERTMANAGER_URL", "value": "http://fleetiq-alertmanager:9093/api/v2/alerts"})
	case "ingest-tcp":
		add("configMapKeyRef", "fleetiq-ingest-tcp-network", "FLEETIQ_TCP_BIND_ADDRESS")
		env = append(env, Document{"name": "FLEETIQ_TCP_IDENTITY_POLICY", "value": "registered-identifiers"})
		for _, key := range []string{"TENANT_ID", "CHANNEL_ID", "PACKAGE_ID", "PACKAGE_VERSION", "IDENTIFIER_AUTHORITY"} {
			add("configMapKeyRef", "fleetiq-ingest-tcp-route", "FLEETIQ_TCP_"+key)
		}
	case "archive-worker":
		for _, key := range []string{"TENANT_ID", "ENDPOINT", "BUCKET", "REGION"} {
			add("configMapKeyRef", "fleetiq-archive-worker", "FLEETIQ_ARCHIVE_"+key)
		}
		for _, key := range []string{"ACCESS_KEY", "SECRET_KEY"} {
			add("secretKeyRef", "fleetiq-archive-worker", "FLEETIQ_ARCHIVE_"+key)
		}
	}
	return env
}

func (f fixtures) workerPolicy(docs []Document) error {
	if len(docs) != 2*len(workerResources)+1 {
		return errors.New("wrong worker inventory")
	}
	for _, d := range docs {
		if object(d["metadata"])["namespace"] != apps {
			return errors.New("wrong worker namespace")
		}
	}
	service := Document{"type": "ClusterIP", "selector": app("alertmanager"), "ports": []any{Document{"name": "router", "port": 9093, "targetPort": "router", "protocol": "TCP"}}}
	if !reflect.DeepEqual(find(docs, "Service", "fleetiq-alertmanager")["spec"], service) {
		return errors.New("unexpected router service")
	}
	for role, q := range workerResources {
		name := "fleetiq-" + role
		if find(docs, "ServiceAccount", name)["automountServiceAccountToken"] != false {
			return errors.New("unexpected worker account")
		}
		spec := object(find(docs, "Deployment", name)["spec"])
		template := object(spec["template"])
		if !reflect.DeepEqual(spec["selector"], Document{"matchLabels": app(role)}) || !reflect.DeepEqual(object(template["metadata"])["labels"], app(role)) || spec["progressDeadlineSeconds"] != 300 || !reflect.DeepEqual(spec["strategy"], Document{"type": "Recreate"}) {
			return errors.New("unexpected worker controller")
		}
		pod := object(template["spec"])
		containers := list(pod["containers"])
		if len(containers) != 1 {
			return errors.New("expected exactly one worker")
		}
		c := object(containers[0])
		security := maps.Clone(restrictedPod)
		if role != "alertmanager" {
			delete(security, "fsGroup")
		}
		if len(pod) != 8 || pod["serviceAccountName"] != name || pod["automountServiceAccountToken"] != false || pod["enableServiceLinks"] != false || pod["terminationGracePeriodSeconds"] != 60 || !reflect.DeepEqual(pod["securityContext"], security) || !reflect.DeepEqual(pod["nodeSelector"], Document{consumer: "fleetiq", "k8s-infrastructure.io/role": "worker"}) {
			return errors.New("unexpected worker pod boundary")
		}
		resources := Document{"requests": Document{"cpu": q[0], "memory": q[1]}, "limits": Document{"cpu": q[2], "memory": q[3]}}
		if c["name"] != role || c["imagePullPolicy"] != "Never" || !reflect.DeepEqual(c["securityContext"], restrictedContainer) || !reflect.DeepEqual(c["resources"], resources) || c["envFrom"] != nil || c["lifecycle"] != nil {
			return errors.New("unexpected worker resources or execution")
		}
		if role == "alertmanager" {
			if err := demoRouter(pod, c); err != nil {
				return err
			}
			continue
		}
		if c["image"] != f.image || !reflect.DeepEqual(c["command"], []any{"/usr/local/bin/fleetiq-server"}) || !reflect.DeepEqual(c["args"], []any{role}) || !reflect.DeepEqual(c["env"], workerEnv(role)) {
			return errors.New("worker identity or environment changed")
		}
		var ports any
		if role == "ingest-tcp" {
			ports = []any{Document{"name": "ingest", "containerPort": 55027, "protocol": "TCP"}}
		}
		if !reflect.DeepEqual(c["ports"], ports) || c["startupProbe"] != nil || c["livenessProbe"] != nil || c["readinessProbe"] != nil {
			return errors.New("unexpected worker endpoint")
		}
		volumes := []any{Document{"name": "database-ca", "configMap": Document{"name": "workload-database-ca", "items": []any{Document{"key": "ca.crt", "path": "ca.crt"}}}}}
		mounts := []any{Document{"name": "database-ca", "mountPath": "/etc/fleetiq/database", "readOnly": true}}
		if !reflect.DeepEqual(pod["volumes"], volumes) || !reflect.DeepEqual(c["volumeMounts"], mounts) {
			return errors.New("unexpected worker trust")
		}
	}
	return nil
}

func demoRouter(pod, c Document) error {
	sources := []any{
		Document{"secret": Document{"name": "fleetiq-alertmanager", "items": []any{Document{"key": "alertmanager.yml", "path": "alertmanager.yml"}}}},
		Document{"configMap": Document{"name": "fleetiq-alertmanager-receiver-ca", "items": []any{Document{"key": "ca.crt", "path": "receiver/ca.crt"}}}},
	}
	if c["image"] != data.AlertmanagerImage() || c["command"] != nil {
		return errors.New("unreviewed router image")
	}
	return checkRouter(pod, c, Document{"name": "configuration", "projected": Document{"defaultMode": 288, "sources": sources}})
}
