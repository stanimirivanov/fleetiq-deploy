package verification_test

import (
	"strings"
	"testing"

	v "github.com/stanimirivanov/fleetiq-deploy/internal/verification"
)

func images() v.Images {
	var i v.Images
	i.ArtifactID = "456"
	i.Head = head
	i.SchemaVersion = 1
	i.Archive = strings.Repeat("1", 64)
	i.ObservedArchive = i.Archive
	i.Packaging = strings.Repeat("2", 64)
	i.ExpectedPackaging = i.Packaging
	i.Backend = v.Image{ID: "sha256:" + strings.Repeat("3", 64), Source: "platform", Revision: head, Packaging: i.Packaging}
	i.Edge = v.Image{ID: "sha256:" + strings.Repeat("4", 64), Source: "ux", Revision: head, Packaging: i.Packaging}
	i.ExpectedBackend = i.Backend
	i.ExpectedEdge = i.Edge
	i.BackendTag = i.Backend.ID
	i.EdgeTag = i.Edge.ID
	return i
}

func TestRecordedImages(t *testing.T) {
	for _, alter := range []func(*v.Images){
		func(i *v.Images) { i.Head = "" }, func(i *v.Images) { i.SchemaVersion++ },
		func(i *v.Images) { i.Archive = "" }, func(i *v.Images) { i.ObservedArchive = i.Packaging },
		func(i *v.Images) { i.ExpectedPackaging = "" }, func(i *v.Images) { i.Backend.Packaging = "" },
		func(i *v.Images) { i.Edge.Source = "platform" }, func(i *v.Images) { i.Backend.Revision = "" }, func(i *v.Images) { i.Edge.Development = true },
		func(i *v.Images) { i.EdgeTag = i.Backend.ID }, func(i *v.Images) { i.BackendTag = "" },
		func(i *v.Images) { i.Edge.ID = i.Backend.ID; i.ExpectedEdge.ID = i.Edge.ID; i.EdgeTag = i.Edge.ID },
	} {
		i := images()
		alter(&i)
		if i.Verified(head) {
			t.Fatal("altered recording accepted")
		}
		if !images().Verified(head) {
			t.Fatal("restoration failed")
		}
	}
}
