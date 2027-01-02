package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/stanimirivanov/fleetiq-deploy/internal/cli"
)

func main() {
	// Let verify report EPIPE on stderr instead of dying on a closed stdout.
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		signal.Ignore(syscall.SIGPIPE)
	}
	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
