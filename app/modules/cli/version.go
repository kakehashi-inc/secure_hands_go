package cli

import "secure_hands/app/modules"

// VersionCmd prints the version of the executable.
type VersionCmd struct{}

// Run prints the version: the bare value in the text and quiet modes, and
// {"version": "..."} with --json.
func (c *VersionCmd) Run(env *Env) error {
	env.Text("%s", modules.AppVersion)
	env.Quiet(modules.AppVersion)
	return env.JSON(map[string]string{"version": modules.AppVersion})
}
