package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const previewDatabase = `apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: fleetiq-db, namespace: fleetiq-data, annotations: {helm.sh/resource-policy: keep, argocd.argoproj.io/sync-options: 'Prune=false,Delete=false'}}
spec:
  imageName: registry.invalid/postgresql:18.1@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  instances: 1
  enableSuperuserAccess: false
  primaryUpdateStrategy: unsupervised
  storage: {storageClass: local-retained, size: 2Gi}
  resources: {requests: {cpu: 100m, memory: 64Mi}, limits: {cpu: 200m, memory: 128Mi}}
  bootstrap: {initdb: {database: fleet, owner: fleetiq_migrator, secret: {name: migration-owner}}}
  managed:
    roles:
      - name: fleetiq_runtime
        ensure: present
        login: true
        superuser: false
        createdb: false
        createrole: false
        replication: false
        bypassrls: false
        inherit: false
        inRoles: []
        passwordSecret: {name: runtime-user}
  postgresql:
    parameters: {password_encryption: scram-sha-256}
    pg_hba: [hostssl all all all scram-sha-256]
`

func TestBaseDatabaseRetainsSeparateRolesAndTLS(t *testing.T) {
	docs, err := manifests.Documents([]byte(previewDatabase))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.BaseDataPolicy(docs[0], manifests.PreviewState{ProviderLocal: true}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"credential sharing", "name: runtime-user", "name: migration-owner"},
		{"role sharing", "name: fleetiq_runtime", "name: fleetiq_migrator"},
		{"superuser", "superuser: false", "superuser: true"},
		{"insecure HBA", "hostssl all all all scram-sha-256", "host all all all trust"},
		{"versionless image", ":18.1@sha256:", "@sha256:"},
		{"bad local storage size", "size: 2Gi", "size: 5Gi"},
		{"prunable database", "helm.sh/resource-policy: keep", "helm.sh/resource-policy: delete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := manifests.Documents([]byte(strings.Replace(previewDatabase, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.BaseDataPolicy(docs[0], manifests.PreviewState{ProviderLocal: true}); err == nil {
				t.Fatal("weakened data policy accepted")
			}
		})
	}
}
