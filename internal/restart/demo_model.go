package restart

import (
	"context"
	"os"
	"time"

	"github.com/stanimirivanov/deployment-primitives/process"
	"golang.org/x/sys/unix"
)

// Exact stdout of the pinned renderer, reviewed in internal/cli/testdata/demo.json.
// Pin the complete model, including extensions and any otherwise unknown fields.
// A renderer or topology update requires reviewing the whole fixture again.
const demoModelSHA = "aac4d591272f810f7a8875a50160550da1ab8719eaf6f8432575d3c864c061f5"

func (s *site) verifyDemoModel(ctx context.Context, inputs demoFiles, simulator string) error {
	// Pass only the validated bytes. Reopening paths could select different files.
	spec := process.Spec{Executable: s.compose, MaxStdout: 4 << 20, MaxStderr: 1 << 20, Timeout: 15 * time.Second, Cleanup: 2 * time.Second}
	for _, data := range [][]byte{inputs.base, inputs.pipeline, inputs.demo} {
		fd, err := unix.MemfdCreate("compose.yaml", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
		if err != nil {
			return demoRefused
		}
		f := os.NewFile(uintptr(fd), "compose.yaml")
		defer f.Close()
		if _, err = f.Write(data); err != nil {
			return demoRefused
		}
		if _, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL); err != nil {
			return demoRefused
		}
		spec.ExtraFiles = append(spec.ExtraFiles, f)
	}
	argv := []string{s.compose.Name(),
		"--project-name", "fleetiq-dev-offline", "--project-directory", "/offline/local",
		"--file", "/proc/self/fd/3", "--file", "/proc/self/fd/4", "--file", "/proc/self/fd/5",
		"--profile", "demo-send", "config", "--format", "json"}
	// No owner configuration, daemon, actual credentials or generated identity.
	env := []string{"HOME=/offline", "PATH=/usr/bin:/bin", "COMPOSE_DISABLE_ENV_FILE=1", "DOCKER_HOST=unix:///dev/null",
		"FLEETIQ_OWNER=offline",
		"FLEETIQ_POSTGRES_IMAGE=postgres:offline",
		"FLEETIQ_BACKEND_IMAGE=backend:offline",
		"FLEETIQ_EDGE_IMAGE=edge:offline",
		"FLEETIQ_HTTPS_PORT=58443",
		"FLEETIQ_BROWSER_ORIGIN=" + demoBrowser,
		"FLEETIQ_OIDC_ISSUER=" + demoIssuer,
		"FLEETIQ_OIDC_CLIENT_ID=offline",
		"FLEETIQ_OIDC_IDENTITY_AUTHORITY=simulator-demo",
		"FLEETIQ_DATABASE_PASSWORD_FILE=/offline/database-password",
		"FLEETIQ_OIDC_SECRET_FILE=/offline/oidc-client-secret",
		"FLEETIQ_TCP_PORT=55027",
		"FLEETIQ_TCP_IDENTITY_POLICY=registered-identifiers",
		"FLEETIQ_TCP_TENANT_ID=offline",
		"FLEETIQ_TCP_CHANNEL_ID=teltonika-tcp",
		"FLEETIQ_TCP_PACKAGE_ID=vendor.teltonika",
		"FLEETIQ_TCP_PACKAGE_VERSION=simulator-demo-1",
		"FLEETIQ_SIMULATOR_IMAGE=" + simulator,
		"FLEETIQ_DEMO_USER=1000:1000",
		"FLEETIQ_DEMO_ISSUER_DIR=/offline/demo-issuer",
		"FLEETIQ_DEMO_INPUT_DIR=/offline/demo-inputs",
		"FLEETIQ_DEMO_CADDY_FILE=/offline/demo-public/Caddyfile",
		"FLEETIQ_DEMO_CA_FILE=/offline/demo-public/ca.crt",
		"FLEETIQ_DEMO_CERT_FILE=/offline/demo-public/tls.crt",
		"FLEETIQ_DEMO_KEY_FILE=/offline/demo-public/tls.key",
	}
	result, err := process.Run(ctx, spec.WithInvocation(argv, s.root, env, nil))
	if err != nil || ctx.Err() != nil || sum(result.Stdout()) != demoModelSHA {
		return demoRefused
	}
	return nil
}
