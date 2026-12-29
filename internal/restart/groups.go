package restart

import (
	"slices"
	"strings"
)

const (
	routerService       = "alertmanager"
	notificationService = "notification-worker"
	listenerService     = "tcp-ingestion"
	combinedUp          = "pipeline-analytics-up"
)

type overlayGroup struct {
	journal                   string
	files, services, networks []string
}

var serviceNetworks = map[string][]string{
	archiveService:     {"database", "archive-egress"},
	"analytics-worker": {"database"}, notificationService: {"database", "notifications"}, routerService: {"notifications", "receiver-egress"},
	"projection-worker": {"database"}, "replay-worker": {"database"}, "semantic-worker": {"database"}, listenerService: {"database", "device-ingress"},
}

// Service order is part of the approval format. Keep each standalone group
// intact. Combined observations store analytics first and the device bridge separately.
var (
	analyticsGroup = overlayGroup{analyticsJournal, []string{overlayFile}, []string{"analytics-worker", notificationService, routerService}, []string{"notifications", "receiver-egress"}}
	pipelineGroup  = overlayGroup{pipelineJournal, []string{"pipeline/compose.yaml"}, []string{"projection-worker", "replay-worker", "semantic-worker", listenerService}, []string{"device-ingress"}}
	combinedGroup  = overlayGroup{pipelineJournal, slices.Concat(pipelineGroup.files, analyticsGroup.files), slices.Concat(analyticsGroup.services, pipelineGroup.services), slices.Concat(analyticsGroup.networks, pipelineGroup.networks)}
	overlayActions = map[string]struct {
		group overlayGroup
		up    bool
	}{
		"analytics-up":   {analyticsGroup, true},
		"analytics-stop": {analyticsGroup, false},
		"pipeline-up":    {pipelineGroup, true},
		"pipeline-stop":  {pipelineGroup, false},
		combinedUp:       {combinedGroup, true},
	}
)

func (g overlayGroup) combined() bool { return len(g.files) == 2 }
func (g overlayGroup) description(sel overlaySelection) string {
	text := strings.Join(g.services, " ")
	if slices.Contains(g.services, listenerService) {
		text += " 127.0.0.1:" + sel.Port + " registered identifiers do not authenticate devices"
	}
	return text
}

func (g overlayGroup) indices(target overlayGroup) []int {
	var indices []int
	for i, name := range g.services {
		if slices.Contains(target.services, name) {
			indices = append(indices, i)
		}
	}
	return indices
}

func (g overlayGroup) subset(sel overlaySelection, target overlayGroup) overlaySelection {
	if !g.combined() || target.combined() {
		return sel
	}
	part := overlaySelection{Backend: sel.Backend}
	for _, i := range g.indices(target) {
		part.Hashes = append(part.Hashes, sel.Hashes[i])
	}
	if target.journal == pipelineJournal {
		part.Port, part.Channel = sel.Port, sel.Channel
	} else {
		part.Router, part.RouterID, part.File = sel.Router, sel.RouterID, sel.File
	}
	return part
}

// Expand a standalone observation without inventing identities for absent members.
func (g overlayGroup) expand(old overlayGroup, m membership) membership {
	if !g.combined() || old.combined() {
		return m
	}
	result := emptyMembership(len(g.services))
	for j, i := range g.indices(old) {
		result.IDs[i], result.Starts[i], result.Running[i] = m.IDs[j], m.Starts[j], m.Running[j]
	}
	if old.journal == pipelineJournal {
		result.Device = m.Networks[0]
	} else {
		result.Networks = m.Networks
	}
	return result
}

// IsOverlay reports whether the installed action selects a local overlay.
func IsOverlay(action string) bool {
	_, ok := overlayActions[action]
	return ok || action == archivePrepare || archiveAction(action)
}
