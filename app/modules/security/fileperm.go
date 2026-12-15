// Package security holds the security primitives shared by the server and
// the CLI.
package security

import "fmt"

// InsecurePermissionsError reports a file or directory whose owner or access
// rights would let other users read it. Fix tells the operator how to correct
// it; nothing is changed automatically.
type InsecurePermissionsError struct {
	Path   string
	Detail string // what is wrong, e.g. "mode 0755"; empty when Fix says it all
	Fix    string // e.g. `run "chmod 700 /srv/data"`
}

func (e *InsecurePermissionsError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("insecure permissions on %s: %s", e.Path, e.Fix)
	}
	return fmt.Sprintf("insecure permissions on %s (%s): %s", e.Path, e.Detail, e.Fix)
}
