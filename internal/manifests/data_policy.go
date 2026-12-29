package manifests

import (
	"errors"
	"reflect"
	"regexp"
)

var postgresTag = regexp.MustCompile(`:[1-9][0-9]*\.[0-9]+(?:-[a-z0-9.-]+)?@sha256:`)
var storageQuantity = regexp.MustCompile(`^[1-9][0-9]*Gi$`)
var localStorageQuantity = regexp.MustCompile(`^[1-4]Gi$`)

// BaseDataPolicy verifies the ordinary preview database's retention, ownership,
// credential separation and TLS. The scoped DatabaseRole and HBA phase matrix
// must additionally qualify its own exact identities and grants.
func BaseDataPolicy(cluster Document, state PreviewState) error {
	meta := object(cluster["metadata"])
	annotations := object(meta["annotations"])
	if annotations["helm.sh/resource-policy"] != "keep" || annotations["argocd.argoproj.io/sync-options"] != "Prune=false,Delete=false" {
		return errors.New("retained database cannot be auto-pruned")
	}
	spec := object(cluster["spec"])
	if err := clusterPolicy(spec, state); err != nil {
		return err
	}
	bootstrap := object(spec["bootstrap"])
	initdb := object(bootstrap["initdb"])
	owner := text(initdb["owner"])
	secret := text(object(initdb["secret"])["name"])
	if len(bootstrap) != 1 || len(initdb) != 3 || initdb["database"] == nil || owner == "" || owner == "postgres" || secret == "" {
		return errors.New("unreviewed database initialization")
	}
	roles := list(object(spec["managed"])["roles"])
	if len(roles) != 1 {
		return errors.New("ordinary preview requires exactly one runtime role")
	}
	role := object(roles[0])
	roleName := text(role["name"])
	password := text(object(role["passwordSecret"])["name"])
	if roleName == "" || roleName == "postgres" || roleName == owner || password == "" || password == secret || role["ensure"] != "present" || role["login"] != true || !reflect.DeepEqual(role["inRoles"], []any{}) {
		return errors.New("unreviewed runtime database role or credential")
	}
	for _, privilege := range []string{"superuser", "createdb", "createrole", "replication", "bypassrls", "inherit"} {
		if role[privilege] != false {
			return errors.New("runtime database role has an unreviewed privilege")
		}
	}
	expected := Document{"parameters": Document{"password_encryption": "scram-sha-256"}, "pg_hba": []any{"hostssl all all all scram-sha-256"}}
	if !reflect.DeepEqual(spec["postgresql"], expected) {
		return errors.New("unreviewed authentication or recovery configuration")
	}
	return nil
}

func clusterPolicy(spec Document, state PreviewState) error {
	for _, key := range []string{"externalClusters", "backup"} {
		if _, ok := spec[key]; ok {
			return errors.New("unreviewed database recovery configuration")
		}
	}
	image := text(spec["imageName"])
	if !digestImage.MatchString(image) || !postgresTag.MatchString(image) {
		return errors.New("CNPG requires a version tag and immutable digest")
	}
	count, strategy := 1, "unsupervised"
	if state.Nonlocal {
		count, strategy = 3, "supervised"
	}
	if spec["instances"] != count || spec["enableSuperuserAccess"] != false || spec["primaryUpdateStrategy"] != strategy {
		return errors.New("unreviewed database instance or update policy")
	}
	storage := object(spec["storage"])
	if text(storage["storageClass"]) == "" || !storageQuantity.MatchString(text(storage["size"])) {
		return errors.New("unreviewed database storage")
	}
	if state.ProviderLocal && (storage["storageClass"] != "local-retained" || !localStorageQuantity.MatchString(text(storage["size"]))) {
		return errors.New("local provider permits whole 1-4Gi retained claims")
	}
	if err := ResourcePolicy(object(spec["resources"])); err != nil {
		return err
	}
	return nil
}
