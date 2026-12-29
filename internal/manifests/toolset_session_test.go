package manifests_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
	manifestlock "github.com/stanimirivanov/fleetiq-deploy/tools/manifests"
)

type snapshots map[string]string

func (s snapshots) Open(name string) (io.ReadCloser, error) {
	value, ok := s[name]
	if !ok {
		return nil, fmt.Errorf("missing fixture input")
	}
	return io.NopCloser(strings.NewReader(value)), nil
}

func reviewedFixture(t *testing.T) (manifests.Lock, snapshots) {
	t.Helper()
	lock, err := manifests.ParseLock([]byte(manifestlock.Reviewed()))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := lock.Inputs("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	input := make(snapshots)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name, "schemas/") {
			input[entry.Name] = `{"type":"object","properties":{"field":{"$ref":"#/definitions/field"}}}`
		} else {
			input[entry.Name] = "reviewed " + entry.Name
		}
	}
	return lock, input
}

func TestVerifiedToolSessionUsesPrivateCopies(t *testing.T) {
	lock, input := reviewedFixture(t)
	versions := map[string]string{"conftest": "Conftest: 0.71.1\nOPA: 1.0.0", "helm": "v4.3.1+g123", "kustomize": "v5.8.3", "kubeconform": "v0.8.0"}
	var calls []manifests.Invocation
	execute := func(_ context.Context, call manifests.Invocation) ([]byte, error) {
		calls = append(calls, call)
		name := filepath.Base(call.Program)
		bytes, err := os.ReadFile(call.Program)
		if err != nil {
			t.Fatal(err)
		}
		if string(bytes) != "reviewed "+name {
			t.Fatalf("wrong executable bytes: %s", name)
		}
		if !filepath.IsAbs(call.Program) || filepath.Dir(call.Program) == call.Dir {
			t.Fatal("unprotected program")
		}
		env := strings.Join(call.Env, "\n")
		for _, expected := range []string{"PATH=/dev/null", "XDG_DATA_HOME=", "KUBECONFIG=", "HELM_PLUGINS="} {
			if !strings.Contains(env, expected) {
				t.Fatalf("missing isolation %s", expected)
			}
		}
		if len(calls) > 4 {
			return []byte("rendered"), nil
		}
		return []byte(versions[name]), nil
	}
	session, err := manifests.OpenToolset(context.Background(), lock, input, execute)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 {
		t.Fatalf("version checks: %d", len(calls))
	}
	input["helm"] = "changed after verification"
	input["schemas/namespace_v1.json"] = "changed after verification"
	location := session.SchemaLocation()
	schemaPath := strings.ReplaceAll(strings.ReplaceAll(location, "{{.ResourceKind}}", "namespace"), "{{.ResourceAPIVersion}}", "v1")
	if got, err := os.ReadFile(schemaPath); err != nil || !strings.Contains(string(got), "#/definitions/field") {
		t.Fatal("verified schema not retained")
	}
	if _, err := session.Run(context.Background(), "helm", []string{"template", "fleet"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	private := filepath.Dir(calls[0].Program)
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(private); !os.IsNotExist(err) {
		t.Fatal("private tools remain")
	}
	if _, err := session.Run(context.Background(), "helm", nil, t.TempDir()); err == nil {
		t.Fatal("closed session allowed execution")
	}
}

func TestSchemaRefusalPrecedesEveryNativeCommand(t *testing.T) {
	for _, schema := range []string{`{"$ref":"https://invalid.invalid","$ref":"#"}`, `{"properties":{"a":{"$ref":"https://invalid.invalid/schema"}}}`, `{"$ref":false}`, `{"$ref":"../external.json"}`, `{"type":`} {
		lock, input := reviewedFixture(t)
		input["schemas/ciliumnetworkpolicy_v2.json"] = schema
		called := false
		execute := func(context.Context, manifests.Invocation) ([]byte, error) { called = true; return nil, nil }
		session, err := manifests.OpenToolset(context.Background(), lock, input, execute)
		if err == nil || session != nil || called {
			t.Fatalf("unsafe schema processed: %s", schema)
		}
	}
}

func TestVersionMismatchRefusesToolset(t *testing.T) {
	lock, input := reviewedFixture(t)
	var calls []manifests.Invocation
	exec := func(_ context.Context, call manifests.Invocation) ([]byte, error) {
		calls = append(calls, call)
		return []byte("Conftest: 0.71.10"), nil
	}
	if got, err := manifests.OpenToolset(context.Background(), lock, input, exec); err == nil || got != nil {
		t.Fatal("mismatched version accepted")
	}
	if len(calls) != 1 {
		t.Fatal("commands continued after version refusal")
	}
	if _, err := os.Stat(calls[0].Program); !os.IsNotExist(err) {
		t.Fatal("failed toolset left private binary")
	}
}
