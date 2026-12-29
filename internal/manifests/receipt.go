package manifests

import (
	"maps"
	"slices"
)

func (e CandidateEvidence) complete() error {
	if e.Activation != "not-performed" || e.Kubernetes != "1.35.0" ||
		!maps.Equal(e.Tools, map[string]string{"helm": "4.3.1", "conftest": "0.71.1", "kustomize": "5.8.3", "kubeconform": "0.8.0"}) ||
		e.Bootstrap.Resources != 6 || e.Bootstrap.Schemas != 6 || e.Bootstrap.Execution != "not-performed" ||
		e.Bootstrap.Authorization != "not-granted" || e.Bootstrap.Ownership != "not-observed" ||
		!slices.Equal(e.Bootstrap.Namespaces, []string{apps, dataNamespace, "fleetiq-releases"}) ||
		e.NetworkSchemas != 27 || e.ArgoSchemas != 2 || e.WorkflowSchemas != 18 || e.OperationSchemas != 13 ||
		!maps.Equal(e.WorkflowCounts, map[string]int{"demo": 3, "example": 3, "grant": 3, "withdraw": 3, "grant-v2": 3, "withdraw-v2": 3}) ||
		!maps.Equal(e.ProjectionSchemas, map[string]int{apps: 17, projectionApps: 17, "reader": 10, "authorization": 50}) ||
		!maps.Equal(e.FixtureSchemas, map[string]int{"clock-neutral": 4, "clock-neutral-missing-sample": 4, "database": 14, "gateway-neutral": 13, "gateway-neutral-candidate": 1, "ingestion": 7, "services": 20}) ||
		!maps.Equal(e.Workers, map[string]int{"archiveMaintenanceSchemas": 17, "archivePublicationSchemas": 17, "maintenanceSchemas": 17, "runtimeSchemas": 17}) ||
		!maps.Equal(e.DemoData, map[string]int{"bootstrap": 10, "migration": 10, "runtime": 10, "rebuild-current": 11, "rebuild-current-owner": 11, "rebuild-current-observer": 12, "rebuild-current-observer-owner": 12}) ||
		len(e.Fingerprints) != len(e.DemoData) || !slices.Equal(e.ScopedSchemas, []int{27, 27, 27, 27, 38}) {
		return ErrIncomplete
	}
	if !maps.Equal(e.Fingerprints, phaseIdentities) {
		return ErrIncomplete
	}
	states := PreviewStates()
	counts := []int{18, 18, 18, 18, 19, 19, 29, 29, 29}
	if len(e.States) != len(counts) || len(states) != len(counts) {
		return ErrIncomplete
	}
	for i, n := range counts {
		if e.States[i] != (PreviewMeasurement{states[i], n, n}) {
			return ErrIncomplete
		}
	}
	return nil
}

// Receipt exposes only the original offline manifest sensor contract.
func (e CandidateEvidence) Receipt() (Document, error) {
	if err := e.complete(); err != nil {
		return nil, err
	}
	measured := func(n int) Document { return Document{"resources": n, "schemas": n} }
	phases := Document{}
	for phase, n := range e.DemoData {
		m := measured(n)
		m["fingerprint"] = e.Fingerprints[phase]
		phases[phase] = m
	}
	demo := measured(e.NetworkSchemas)
	demo["execution"] = "not-performed"
	demo["fixtureSchemas"] = e.FixtureSchemas
	owners := e.WorkflowSchemas - e.WorkflowCounts["example"] - e.WorkflowCounts["demo"]
	return Document{
		"kubernetes": e.Kubernetes, "bootstrap": e.Bootstrap, "tools": e.Tools, "states": e.States, "activation": e.Activation,
		"minimalDemo": demo, "minimalDemoArgo": Document{"schemas": e.ArgoSchemas}, "minimalDemoWorkers": e.Workers,
		"minimalDemoData": Document{
			"phases": phases, "operationSchemas": e.OperationSchemas, "workflowResources": e.WorkflowCounts["demo"], "workflowSchemas": e.WorkflowCounts["demo"],
			"rebuildOwnerWorkflows": measured(owners), "rebuildObserverRuntime": measured(e.ProjectionSchemas[apps]),
			"connections": connectionBudget(), "execution": "not-performed"},
		"projectionReader": Document{"observer": measured(e.ProjectionSchemas[projectionApps]), "reader": measured(e.ProjectionSchemas["reader"]), "authorization": measured(e.ProjectionSchemas["authorization"])},
		"workloadDatabase": Document{"selected": len(commands[:3]), "phases": len(e.ScopedSchemas) - 1},
	}, nil
}

// The backend digest pins the ordered command pool limits. The demo cluster
// policy independently requires max_connections=64. Reserve two for rebuild.
func connectionBudget() Document {
	normal := 10 + 8 + 2 + 4 + 2 + 4 + 4
	archive := normal + 2
	ceiling := archive + 2
	return Document{"normal": normal, "withArchive": archive, "conservativeCeiling": ceiling, "remaining": 64 - ceiling}
}

// Preserve each ordered phase independently of the schema count.
var phaseIdentities = map[string]string{
	"migration":                      "sha256:3a123fddde1efe4360a155345a61a26e12c4e4564f18b1fc9b4092da5aed5510",
	"bootstrap":                      "sha256:f0481a1450554b4ee0da8277042817a2664a098d621fca668ac9877b4f703346",
	"runtime":                        "sha256:f4f687448401c6c70b5b32200206a6afff013eee1e341501109a21fa5116f925",
	"rebuild-current-owner":          "sha256:faaedcef017f8b9780528c01a9678d48ac23a7e737535ee1b3c47687bedf7524",
	"rebuild-current":                "sha256:47025348e54655d87b10ab563b77284eeaf7bcca9adf4ba886840c53a15bbeaa",
	"rebuild-current-observer-owner": "sha256:a984106a41d1f4ff111c5a300ad559a713bb6d4f1d72e145415b57be5a1ad266",
	"rebuild-current-observer":       "sha256:aef3a81fbeaec565df21383bfb75127936aa9803565aec43af5c862133d07645",
}
