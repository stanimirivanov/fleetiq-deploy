package release

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"reflect"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"go.yaml.in/yaml/v3"
)

type protection struct {
	Ref, Revision, Tree, PolicyDigest          string
	Protected, Complete, EnforceAdmins, Locked bool
	ForcePush, Deletion, ForkSync              *bool
}

func (p protection) valid() bool {
	return p.Complete &&
		p.Ref == "refs/heads/environments/local/active" &&
		p.Protected &&
		p.Locked &&
		p.EnforceAdmins &&
		p.ForcePush != nil &&
		!*p.ForcePush &&
		p.Deletion != nil &&
		!*p.Deletion &&
		p.ForkSync != nil &&
		!*p.ForkSync &&
		hashPattern.MatchString(p.PolicyDigest)
}

// Files is the complete reviewed projection of the two active directories and
// control registration. Require the exact closed set, including ordinary modes.

func (b bundle) sources(r review) (string, bool) {
	if !r.Before.valid() || !reflect.DeepEqual(r.Before, r.After) || len(r.Files) != 6 {
		return "", false
	}
	var pairs [][2]string
	for _, role := range []string{"data", "runtime"} {
		for _, kind := range []string{"application", "project"} {
			name := role + "-" + kind + ".yaml"
			path := "gitops/local/" + name
			expected, e := data.Release().ReadFile(path)
			raw := b.read(name, 512<<10)
			if e != nil || !bytes.Equal(expected, raw) || r.Files[path] != "100644:"+digest(raw) {
				return "", false
			}
			pairs = append(pairs, [2]string{path, digest(raw)})
		}
		path := "releases/active/local/" + role + "/manifests.yaml"
		raw := b.read(role+".yaml", 512<<10)
		if r.Files[path] != "100644:"+digest(raw) || !phaseScope(raw, role, r.Profile) {
			return "", false
		}
	}
	raw, e := json.Marshal(pairs)
	return digest(raw), e == nil
}

func phaseScope(raw []byte, role, profile string) bool {
	allowed := map[string]string{"NetworkPolicy": "networking.k8s.io/v1"}
	ns := "fleetiq-data"
	if role == "data" {
		allowed["Cluster"] = "postgresql.cnpg.io/v1"
	} else {
		ns = "fleetiq-apps"
		allowed["Deployment"] = "apps/v1"
		allowed["Service"] = "v1"
		allowed["ServiceAccount"] = "v1"
		allowed["Gateway"] = "gateway.networking.k8s.io/v1"
		allowed["HTTPRoute"] = "gateway.networking.k8s.io/v1"
		allowed["CiliumNetworkPolicy"] = "cilium.io/v2"
	}
	seen := map[string]bool{}
	policy := false
	d := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var obj map[string]any
		e := d.Decode(&obj)
		if e == io.EOF {
			return len(seen) > 0 && (profile != "scoped-database" || role != "runtime" || policy)
		}
		if e != nil || len(seen) >= 32 {
			return false
		}
		kind, _ := obj["kind"].(string)
		meta, _ := obj["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		key := kind + "/" + name
		if allowed[kind] == "" || obj["apiVersion"] != allowed[kind] || meta["namespace"] != ns || name == "" || seen[key] {
			return false
		}
		if v, ok := meta["annotations"]; ok {
			a, ok := v.(map[string]any)
			if !ok {
				return false
			}
			for k := range a {
				if k == "argocd.argoproj.io/hook" || k == "helm.sh/hook" {
					return false
				}
			}
		}
		seen[key] = true
		policy = policy || kind == "NetworkPolicy" || kind == "CiliumNetworkPolicy"
	}
}
