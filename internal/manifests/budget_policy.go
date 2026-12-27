package manifests

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var memoryQuantity = regexp.MustCompile(`^[0-9]+(Mi|Gi)$`)

func parseNumber(value any) float64 {
	number, err := strconv.ParseFloat(fmt.Sprint(value), 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return math.NaN()
	}
	return number
}
func cpuQuantity(value any) float64 {
	if s, ok := value.(string); ok && strings.HasSuffix(s, "m") {
		return parseNumber(strings.TrimSuffix(s, "m")) / 1000
	}
	return parseNumber(value)
}
func memoryMi(value any) float64 {
	s := text(value)
	if !memoryQuantity.MatchString(s) {
		return math.NaN()
	}
	number := parseNumber(s[:len(s)-2])
	if strings.HasSuffix(s, "Gi") {
		number *= 1024
	}
	return number
}

// ResourcePolicy checks positive, bounded CPU and memory requests and limits.
func ResourcePolicy(resources Document) error {
	for _, rule := range []struct {
		name  string
		parse func(any) float64
		bound float64
	}{{"cpu", cpuQuantity, 4}, {"memory", memoryMi, 8192}} {
		request := rule.parse(object(resources["requests"])[rule.name])
		limit := rule.parse(object(resources["limits"])[rule.name])
		if !(request > 0 && request <= limit && limit <= rule.bound) {
			return errors.New("invalid or unbounded resources")
		}
	}
	return nil
}

type workloadBudget struct {
	pods      int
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
				if !ok || instances < 1 {
					return errors.New("invalid database instance count")
				}
				workloads = append(workloads, workloadBudget{pods: instances + 1, resources: object(spec["resources"]), storage: object(spec["storage"])["size"]})
			case "Deployment":
				replicas, ok := spec["replicas"].(int)
				if !ok || replicas < 0 {
					return errors.New("invalid workload replica count")
				}
				containers := list(object(object(spec["template"])["spec"])["containers"])
				if len(containers) != 1 {
					return errors.New("unreviewed container budget")
				}
				pods := 0
				if replicas > 0 {
					pods = replicas + 1
				}
				workloads = append(workloads, workloadBudget{pods: pods, resources: object(object(containers[0])["resources"])})
			}
		}
		for _, quantity := range []struct {
			name  string
			parse func(any) float64
		}{{"cpu", cpuQuantity}, {"memory", memoryMi}} {
			for _, kind := range []string{"requests", "limits"} {
				allowed := quantity.parse(quota[kind+"."+quantity.name])
				required := 0.0
				for _, workload := range workloads {
					required += float64(workload.pods) * quantity.parse(object(workload.resources[kind])[quantity.name])
				}
				if !(allowed > 0 && required <= allowed) {
					return errors.New("quota cannot accommodate selected workload/replacement")
				}
			}
		}
		pods := 0
		for _, workload := range workloads {
			pods += workload.pods
		}
		if !(float64(pods) <= parseNumber(quota["pods"])) {
			return errors.New("Pod quota lacks replacement headroom")
		}
		if namespace == "fleetiq-data" {
			if len(workloads) != 1 || !(float64(workloads[0].pods) <= parseNumber(quota["persistentvolumeclaims"])) || !(float64(workloads[0].pods)*memoryMi(workloads[0].storage) <= memoryMi(quota["requests.storage"])) {
				return errors.New("storage quota lacks replacement headroom")
			}
		}
	}
	return nil
}
