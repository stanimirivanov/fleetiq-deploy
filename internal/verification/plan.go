package verification

import (
	"errors"
	"regexp"
	"strings"
)

type Event struct {
	Name, SHA, Base, Tip, Ref, Source string
}

type Plan struct {
	Route      string
	Qualifiers []string
}

// Git returns stdout for one exact request. An unavailable response must be
// an error, since an empty, successful diff legitimately selects offline.
type Git func(args ...string) (string, error)

var revision = regexp.MustCompile("^[0-9a-f]{40}$")
var incomplete = errors.New("verification incomplete")

func (e Event) Select(git Git) (Plan, error) {
	if git == nil || !revision.MatchString(e.SHA) {
		return Plan{}, incomplete
	}
	checkout, err := git("rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(checkout) != e.SHA {
		return Plan{}, incomplete
	}
	full := Plan{"full", []string{"docker", "product", "simulator", "development"}}
	switch e.Name {
	case "workflow_dispatch":
		if e.Ref != "refs/heads/main" || e.Source != e.SHA {
			return Plan{}, incomplete
		}
		return full, nil
	case "pull_request":
		if !revision.MatchString(e.Base) || !revision.MatchString(e.Tip) {
			return Plan{}, incomplete
		}
		parents, err := git("rev-list", "--parents", "-1", e.SHA)
		if err != nil || strings.TrimSpace(parents) != e.SHA+" "+e.Base+" "+e.Tip {
			return Plan{}, incomplete
		}
		diff, err := git("diff", "--name-status", "--no-renames", "--no-ext-diff", "-z", e.Base, e.SHA, "--")
		if err != nil {
			return Plan{}, incomplete
		}
		route, err := Route(diff)
		if err != nil {
			return Plan{}, err
		}
		switch route {
		case "full":
			return full, nil
		case "development":
			return Plan{route, []string{"development"}}, nil
		default:
			return Plan{Route: route}, nil
		}
	default:
		return Plan{}, incomplete
	}
}
