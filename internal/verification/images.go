package verification

import "strings"

// Image is the recorded inspect projection. Development records label
// presence, regardless of its value. No archive or credentials are read.
type Image struct {
	ID, Source, Revision, Packaging string
	Development                     bool
}

type Images struct {
	ArtifactID                     string
	SchemaVersion                  int
	Head, Archive, ObservedArchive string
	Packaging, ExpectedPackaging   string
	ExpectedBackend, ExpectedEdge  Image
	Backend, Edge                  Image
	BackendTag, EdgeTag            string
}

// Verified compares the reviewed build inventory with one recorded receiver.
func (i Images) Verified(head string) bool {
	if !artifactID.MatchString(i.ArtifactID) || i.SchemaVersion != 1 || i.Head != head || !revision.MatchString(head) ||
		!fingerprint.MatchString(i.Archive) || i.Archive != i.ObservedArchive ||
		!fingerprint.MatchString(i.Packaging) || i.Packaging != i.ExpectedPackaging ||
		i.Backend.ID == i.Edge.ID || i.Backend != i.ExpectedBackend || i.Edge != i.ExpectedEdge {
		return false
	}
	for _, image := range []Image{i.Backend, i.Edge} {
		id, ok := strings.CutPrefix(image.ID, "sha256:")
		if !ok || !fingerprint.MatchString(id) || image.Development || image.Source == "" || !revision.MatchString(image.Revision) || image.Packaging != i.Packaging {
			return false
		}
	}
	return i.BackendTag == i.Backend.ID && i.EdgeTag == i.Edge.ID
}
