package manifestdata

import "embed"

//go:embed local/artifacts.lock.json local/images/backend.Dockerfile* local/images/edge.Dockerfile* local/compose.yaml local/Caddyfile local/backend-entrypoint.sh local/healthcheck.sh
var base embed.FS

func LocalBase() embed.FS { return base }
