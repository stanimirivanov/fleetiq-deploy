package manifestdata

import "embed"

//go:embed contracts/releases/*.json gitops/local/*.yaml tools/manifests/tools.lock.json
var release embed.FS

func Release() embed.FS { return release }
