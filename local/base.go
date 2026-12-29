// Package local embeds reviewed inputs only for the local Compose lifecycle.
package local

import "embed"

//go:embed demo/identity.yaml demo/compose.yaml config.example.json artifacts.lock.json images/backend.Dockerfile* images/edge.Dockerfile* compose.yaml analytics/compose.yaml pipeline/compose.yaml archive/compose.yaml Caddyfile backend-entrypoint.sh healthcheck.sh
var base embed.FS

func LocalBase() embed.FS { return base }
