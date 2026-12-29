package manifests

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	data "github.com/stanimirivanov/fleetiq-deploy"
)

const carrierPath = runtimeChart + "/files/projection-reader-recovery.py"

func verifyCarrier() error {
	b, err := data.Projection().ReadFile(carrierPath)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != "bc9d7d181eac7073a6fadbe53b14cfbd10d81eb11311accd6aeef3c61082e05e" {
		return errors.New("unreviewed recovery carrier")
	}
	return nil
}

func readerContainer(pod Document) Document {
	return named(list(object(pod["spec"])["containers"]), "reader")
}

// Only the recovery image, command and arguments may differ from the
// ordinary reader. Compare the entire pod without modifying either input.
func recoveryPolicy(base, pod Document, tenant, image string) error {
	b, err := data.Projection().ReadFile(carrierPath)
	if err != nil {
		return err
	}
	expected := maps.Clone(base)
	spec := maps.Clone(object(base["spec"]))
	reader := maps.Clone(readerContainer(base))
	if reader == nil {
		return errors.New("missing baseline reader")
	}
	reader["image"] = image
	reader["command"] = []any{"python3", "-I", "-u", "-c"}
	reader["args"] = []any{strings.TrimSuffix(string(b), "\n"), "fleet.local.test", "18443", "172.18.0.4", "/api/v1/tenants/" + tenant + "/assets/asset/properties/electrical.voltage/versions/1/current"}
	spec["containers"] = []any{reader}
	expected["spec"] = spec
	if !reflect.DeepEqual(expected, pod) {
		return errors.New("recovery reader differs from reviewed pod")
	}
	return nil
}

func (f fixtures) recovery(ctx context.Context, normal, stalled, copied Document, readers, controls *[]Document) error {
	base := find(*readers, "Pod", "fleetiq-projection-reader-attempt-01")
	selection := maps.Clone(normal)
	selection["qualification"] = "recovery"
	image := "registry.invalid/staged-python@sha256:" + strings.Repeat("a", 64)
	selection["readerImage"] = image
	for _, tenant := range []string{"tenant-recovery-normal", "tenant-recovery-lost-response"} {
		docs, err := f.observer(ctx, projectionApps, selection, true, "--set-literal", "rebuildCurrentObserver.tenant="+tenant)
		if err != nil || len(docs) != 1 {
			return errors.New("recovery reader render failed")
		}
		if err := recoveryPolicy(base, docs[0], tenant, image); err != nil {
			return err
		}
		*readers = append(*readers, docs[0])
		if tenant == "tenant-recovery-normal" {
			guard, err := f.guards(ctx, docs[0], selection)
			if err != nil {
				return err
			}
			*controls = append(*controls, guard...)
		}
	}
	const listener = "gateway.listenerPort=9443"
	alt, err := f.observer(ctx, projectionApps, normal, false, "--set", listener)
	if err != nil || len(alt) != 1 || !slices.Contains(list(readerContainer(alt[0])["args"]), any("fleet.local.test:18443:172.18.0.4:9443")) {
		return errors.New("alternate reader listener unavailable")
	}
	for _, override := range []string{listener, "rebuildCurrentObserver.tenant=tenant-lifecycle", "rebuildCurrentObserver.asset=other", "rebuildCurrentObserver.property=electrical.current", "rebuildCurrentObserver.version=2"} {
		if _, err := f.observer(ctx, projectionApps, selection, true, "--set", override); !errors.Is(err, errRejected) {
			return errors.New("unscoped recovery reader not refused")
		}
	}
	for _, test := range []struct {
		base, change Document
		recovery     bool
	}{
		{selection, Document{"readerImage": "registry.invalid/staged-python:latest"}, true},
		{normal, Document{"qualification": "recovery"}, true},
		{stalled, Document{"readerImage": image}, true},
		{selection, Document{"audience": readerAudience + "-negative"}, true},
		{Document{"attempt": normal["attempt"]}, Document{"phase": "account", "qualification": "stalled-get"}, false},
		{copied, Document{"qualification": "stalled-get"}, false},
		{stalled, Document{"audience": readerAudience + "-negative"}, false},
	} {
		bad := maps.Clone(test.base)
		maps.Copy(bad, test.change)
		if _, err := f.observer(ctx, projectionApps, bad, test.recovery); !errors.Is(err, errRejected) {
			return errors.New("invalid reader qualification not refused")
		}
	}
	return nil
}
