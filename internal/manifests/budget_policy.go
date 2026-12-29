package manifests

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Use whole millicores and MiB. Zero denotes an invalid or absent quantity.
func positive(value any) int64 {
	s := fmt.Sprint(value)
	if strings.Trim(s, "0123456789") != "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

var cores = regexp.MustCompile(`^[0-9]+(\.[0-9]{1,3})?$`)

func cpuMilli(value any) int64 {
	s := fmt.Sprint(value)
	if whole, ok := strings.CutSuffix(s, "m"); ok {
		return positive(whole)
	}
	if !cores.MatchString(s) {
		return 0
	}
	whole, fraction, _ := strings.Cut(s, ".")
	return positive(whole + fraction + strings.Repeat("0", 3-len(fraction)))
}

func memoryMi(value any) int64 {
	s := text(value)
	if n, ok := strings.CutSuffix(s, "Mi"); ok {
		return positive(n)
	}
	if n, ok := strings.CutSuffix(s, "Gi"); ok {
		size := positive(n)
		if size <= math.MaxInt64/1024 {
			return size * 1024
		}
	}
	return 0
}

var quantities = []struct {
	name  string
	parse func(any) int64
	bound int64
}{{"cpu", cpuMilli, 4000}, {"memory", memoryMi, 8192}}

func ResourcePolicy(resources Document) error {
	for _, rule := range quantities {
		request := rule.parse(object(resources["requests"])[rule.name])
		limit := rule.parse(object(resources["limits"])[rule.name])
		if request == 0 || request > limit || limit > rule.bound {
			return errors.New("invalid or unbounded resources")
		}
	}
	return nil
}

type workloadBudget struct {
	pods      int64
	resources Document
	storage   any
}

// BudgetPolicy requires declared quotas to admit the selected steady workloads
// plus one replacement per active workload and the retained database claim.
func BudgetPolicy(resources []Document) error {
	for _, namespace := range []string{"fleetiq-local", "fleetiq-data"} {
		var quota Document
		var workloads []workloadBudget
		for _, item := range resources {
			if object(item["metadata"])["namespace"] != namespace {
				continue
			}
			spec := object(item["spec"])
			switch item["kind"] {
			case "ResourceQuota":
				if quota != nil {
					return errors.New("duplicate preview quota")
				}
				quota = object(spec["hard"])
			case "Cluster":
				instances, ok := spec["instances"].(int)
				if !ok || instances < 1 || instances >= math.MaxInt32 {
					return errors.New("invalid database instance count")
				}
				workloads = append(workloads, workloadBudget{pods: int64(instances) + 1, resources: object(spec["resources"]), storage: object(spec["storage"])["size"]})
			case "Deployment":
				replicas, ok := spec["replicas"].(int)
				if !ok || replicas < 0 || replicas >= math.MaxInt32 {
					return errors.New("invalid workload replica count")
				}
				containers := list(object(object(spec["template"])["spec"])["containers"])
				if len(containers) != 1 {
					return errors.New("unreviewed container budget")
				}
				pods := int64(0)
				if replicas > 0 {
					pods = int64(replicas) + 1
				}
				workloads = append(workloads, workloadBudget{pods: pods, resources: object(object(containers[0])["resources"])})
			}
		}
		remainingPods := positive(quota["pods"])
		if remainingPods == 0 {
			return errors.New("invalid Pod quota")
		}
		for _, workload := range workloads {
			if err := ResourcePolicy(workload.resources); err != nil {
				return err
			}
			if workload.pods > remainingPods {
				return errors.New("Pod quota lacks replacement headroom")
			}
			remainingPods -= workload.pods
		}
		for _, quantity := range quantities {
			for _, kind := range []string{"requests", "limits"} {
				remaining := quantity.parse(quota[kind+"."+quantity.name])
				if remaining == 0 {
					return errors.New("invalid resource quota")
				}
				for _, workload := range workloads {
					perPod := quantity.parse(object(workload.resources[kind])[quantity.name])
					// Compare before multiplying so an oversized input cannot wrap the total.
					if workload.pods > remaining/perPod {
						return errors.New("quota cannot accommodate selected workload/replacement")
					}
					remaining -= workload.pods * perPod
				}
			}
		}
		if namespace == "fleetiq-data" {
			if len(workloads) != 1 {
				return errors.New("expected one database workload")
			}
			db := workloads[0]
			size := memoryMi(db.storage)
			if size == 0 || db.pods > positive(quota["persistentvolumeclaims"]) || db.pods > memoryMi(quota["requests.storage"])/size {
				return errors.New("storage quota lacks replacement headroom")
			}
		}
	}
	return nil
}
