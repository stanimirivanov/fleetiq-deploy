package cli

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/stanimirivanov/fleetiq-deploy/internal/qualification"
)

const verifierPin = "sha256:b127da27ac9b7d316ed392b33ff4e3bc446bd35e509ee43ff37a21095fce52f6"

var uid = regexp.MustCompile("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
var fingerprint = regexp.MustCompile("^[a-f0-9]{64}$")
var jobName = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$")

// This is an independently retained projection, never a Kubernetes client
// or a publisher receipt. The approval digest covers the entire observation.
type observation struct {
	Revision, Before, After, InputDigest, Namespace, Job, JobUID, Condition, ConfigOwner, DeleteUID string
	Immutable, JobGone, PodGone, ConfigGone                                                         bool
	Pods                                                                                            []struct {
		OwnerUID, Phase, ImageID, Message        string
		Controller                               bool
		Exit, RegistryRestarts, VerifierRestarts *int
	}
}

func readRegular(path string, max int64) []byte {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	s, err := f.Stat()
	if err != nil || !s.Mode().IsRegular() || s.Size() > max {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(raw)) != s.Size() {
		return nil
	}
	return raw
}

func checkObservation(dir, pin string) []byte {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil
	}
	raw := readRegular(filepath.Join(dir, "review.json"), 64<<10)
	var r observation
	if fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != pin || json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil {
		return nil
	}
	if !fingerprint.MatchString(r.Before) || r.Before != r.After || r.Namespace != "oci-qualification" || !jobName.MatchString(r.Job) || !uid.MatchString(r.JobUID) || r.Condition != "Complete" || r.ConfigOwner != r.JobUID || !r.Immutable || r.DeleteUID != r.JobUID || !r.JobGone || !r.PodGone || !r.ConfigGone || len(r.Pods) != 1 {
		return nil
	}
	p := r.Pods[0]
	if p.OwnerUID != r.JobUID || !p.Controller || p.Phase != "Succeeded" || !verifiedImage(p.ImageID) {
		return nil
	}
	for _, v := range []*int{p.Exit, p.RegistryRestarts, p.VerifierRestarts} {
		if v == nil || *v != 0 {
			return nil
		}
	}
	in, err := qualification.Check(readRegular(filepath.Join(dir, "reviewed.json"), qualification.MaxBundle), r.InputDigest)
	if err != nil || in.Revision != r.Revision || !qualification.MatchesResult(p.Message, r.Revision, r.InputDigest) {
		return nil
	}
	b, err := json.Marshal(map[string]string{"scope": "offline-only", "source": r.Before, "revision": r.Revision, "review": pin, "jobUID": r.JobUID, "inputDigest": r.InputDigest}, json.Deterministic(true))
	if err != nil {
		return nil
	}
	return append(b, '\n')
}

func pilot(args []string, stdout, stderr io.Writer) int {
	if len(args) != 4 {
		fmt.Fprint(stderr, help)
		return 2
	}
	var b []byte
	if args[1] == "oci-bundle" {
		b, _, _ = qualification.Bundle(args[2], readRegular(args[3], 64<<10))
	} else {
		b = checkObservation(args[2], args[3])
	}
	if len(b) == 0 {
		fmt.Fprintln(stderr, "offline OCI evidence incomplete")
		return 1
	}
	if n, err := stdout.Write(b); err != nil || n != len(b) {
		return 1
	}
	return 0
}

// Accept the runtime digest or a single fully qualified registry path.
var repository = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[1-9][0-9]{0,4})?(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)

func verifiedImage(id string) bool {
	if id == verifierPin {
		return true
	}
	name, pin, ok := strings.Cut(id, "@")
	if !ok || pin != verifierPin || len(name) > 255 || !repository.MatchString(name) {
		return false
	}
	host, _, _ := strings.Cut(name, "/")
	if _, port, ok := strings.Cut(host, ":"); ok {
		_, err := strconv.ParseUint(port, 10, 16)
		return err == nil
	}
	return true
}
