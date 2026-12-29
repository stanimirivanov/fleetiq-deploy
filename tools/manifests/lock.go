// Package manifestlock provides the reviewed manifest tool declaration included
// in the installed verifier. The existing lock remains the source of truth.
package manifestlock

import _ "embed"

//go:embed tools.lock.json
var reviewed string

func Reviewed() string { return reviewed }
