// Synthetic Docker CLI for the installed build test.
package main

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"strings"
)

func main() {
	a := os.Args[1:]
	switch strings.Join(a, " ") {
	case "context show":
		fmt.Println("fixture")
	case "context inspect fixture":
		fmt.Println(`[{"Endpoints":{"docker":{"Host":"unix:///fixture.sock"}}}]`)
	case "--host unix:///fixture.sock info --format {{.OSType}} {{.ID}}":
		if _, e := os.Stat("changed"); e == nil {
			fmt.Println("linux changed")
		} else {
			fmt.Println("linux original")
		}
	default:
		if !slices.Equal(a[:2], []string{"--host", "unix:///fixture.sock"}) {
			os.Exit(1)
		}
		switch a[2] {
		case "buildx":
			home := os.Getenv("HOME")
			if os.Getenv("BUILDX_BUILDER") != "" || os.Getenv("GIT_DIR") != "" || os.Getenv("DOCKER_CONFIG") != home+"/.docker" || os.Getenv("DOCKER_HOST") != a[1] || !strings.HasSuffix(a[9], "/metadata.json") || a[9] != home+"/metadata.json" {
				os.Exit(2)
			}
			f, e := os.OpenFile("calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			must(e)
			_, e = fmt.Fprintln(f, strings.Join(a, " "))
			must(e)
			must(f.Close())
			digit := "a"
			if a[len(a)-1] == ".local/sources/ui" {
				digit = "b"
			}
			id := "sha256:" + strings.Repeat(digit, 64)
			labels := map[string]string{}
			for j, v := range a {
				if v == "--label" {
					k, val, _ := strings.Cut(a[j+1], "=")
					labels[k] = val
				}
			}
			if _, e := os.Stat("dev"); e == nil {
				labels["com.fleetiq.development"] = ""
			}
			if _, e := os.Stat("switch"); e == nil {
				must(os.WriteFile("changed", nil, 0600))
			}
			data, e := json.Marshal(labels)
			must(e)
			must(os.WriteFile(id, data, 0600))
			must(os.WriteFile(a[9], []byte(fmt.Sprintf(`{"containerimage.config.digest":%q}`, id)), 0600))
		case "image":
			if a[3] != "inspect" {
				os.Exit(1)
			}
			data, e := os.ReadFile(a[4])
			must(e)
			id := a[4]
			if _, e := os.Stat("wrong-id"); e == nil {
				id = "other"
			}
			fmt.Printf(`[{"Id":%q,"Config":{"Labels":%s}}]`, id, data)
		default:
			os.Exit(1)
		}
	}
}
func must(e error) {
	if e != nil {
		panic(e)
	}
}
