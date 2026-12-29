package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const budgeting = `apiVersion: v1
kind: ResourceQuota
metadata: {namespace: fleetiq-local, name: fleet-budget}
spec:
  hard: {requests.cpu: "1", requests.memory: 256Mi, limits.cpu: "2", limits.memory: 512Mi, pods: "4"}
---
apiVersion: apps/v1
kind: Deployment
metadata: {namespace: fleetiq-local, name: fleetiq-backend}
spec:
  replicas: 1
  template:
    spec:
      containers:
        - resources:
            requests: {cpu: 100m, memory: 64Mi}
            limits: {cpu: 200m, memory: 128Mi}
---
apiVersion: v1
kind: ResourceQuota
metadata: {namespace: fleetiq-data, name: fleet-data-budget}
spec:
  hard: {requests.cpu: "1", requests.memory: 256Mi, limits.cpu: "2", limits.memory: 512Mi, pods: "2", persistentvolumeclaims: "2", requests.storage: 2Gi}
---
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {namespace: fleetiq-data, name: fleetiq-db}
spec:
  instances: 1
  storage: {size: 1Gi}
  resources:
    requests: {cpu: 100m, memory: 64Mi}
    limits: {cpu: 200m, memory: 128Mi}
`

func TestQuotaAdmitsReplacementAndStorageHeadroom(t *testing.T) {
	docs, err := manifests.Documents([]byte(budgeting))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.BudgetPolicy(docs); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"Pod surge", "pods: \"4\"", "pods: \"1\""},
		{"CPU surge", "requests.cpu: \"1\"", "requests.cpu: 100m"},
		{"replica overflow", "replicas: 1", "replicas: 9223372036854775807"},
		{"fractional pods", `pods: "4"`, `pods: "4.5"`},
		{"negative request", "cpu: 100m", "cpu: -100m"},
		{"sub-millicore", "cpu: 100m", "cpu: 0.1m"},
		{"database replacement claim", "persistentvolumeclaims: \"2\"", "persistentvolumeclaims: \"1\""},
		{"database replacement storage", "requests.storage: 2Gi", "requests.storage: 1Gi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := manifests.Documents([]byte(strings.Replace(budgeting, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.BudgetPolicy(docs); err == nil {
				t.Fatal("insufficient quota admitted")
			}
		})
	}
	docs, err = manifests.Documents([]byte(strings.Replace(budgeting, "replicas: 1", "replicas: 0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	docs[0]["spec"].(manifests.Document)["hard"].(manifests.Document)["pods"] = "1"
	if err := manifests.BudgetPolicy(docs); err != nil {
		t.Fatal("maintenance requires no replacement Pod")
	}
}

func TestExactQuotaBoundary(t *testing.T) {
	// Three Pods at 100m each exactly fill a 0.3 CPU quota.
	input := strings.NewReplacer("replicas: 1", "replicas: 2", "requests.cpu: \"1\"", "requests.cpu: \"0.3\"").Replace(budgeting)
	docs, err := manifests.Documents([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.BudgetPolicy(docs); err != nil {
		t.Fatal(err)
	}
}
