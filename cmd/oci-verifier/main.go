// Command oci-verifier is the tokenless qualification Pod entry point.
package main

import (
	"context"
	"io"
	"os"

	"github.com/stanimirivanov/fleetiq-deploy/internal/qualification"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	f, err := os.Open("/inputs/reviewed.json")
	if err != nil {
		os.Exit(1)
	}
	b, err := io.ReadAll(io.LimitReader(f, qualification.MaxBundle+1))
	if f.Close() != nil || err != nil {
		os.Exit(1)
	}
	raw, err := qualification.VerifyPod(context.Background(), b, os.Args[1])
	if err != nil || len(raw) > 4096 || os.WriteFile("/dev/termination-log", raw, 0600) != nil {
		os.Exit(1)
	}
}
