package cli

import (
	"context"

	"secure_hands/app/modules/services"
)

// CompatCmd groups the commands on the forwarding of imported links.
type CompatCmd struct {
	Status  CompatStatusCmd  `cmd:"" help:"Show whether imported links are forwarded (the local mode also shows how many there are)"`
	Enable  CompatEnableCmd  `cmd:"" help:"Forward imported links to the pages of their files (the setting compat.enabled)"`
	Disable CompatDisableCmd `cmd:"" help:"Stop forwarding imported links; their URLs then answer 404"`
	Links   CompatLinksCmd   `cmd:"" help:"List the imported links and the files they lead to (local mode only)"`
}

// compatStateText returns the -q output of a status: enabled or disabled.
func compatStateText(s services.CompatStatus) string {
	if s.Enabled {
		return "enabled"
	}
	return "disabled"
}

// printCompatStatus prints the status s.
func printCompatStatus(env *Env, s services.CompatStatus) error {
	env.Text("Forwarding of imported links: %s.", compatStateText(s))
	if s.Links != nil {
		env.Text("Imported links: %d download links and %d hotlinks; %d of them no longer lead to a file.",
			s.Links.Download, s.Links.Hotlink, s.Links.Detached)
	}
	env.Quiet(compatStateText(s))
	return env.JSON(s)
}

// CompatStatusCmd shows the state of the forwarding.
type CompatStatusCmd struct{}

// Run prints whether imported links are forwarded and, in the local mode,
// the numbers of the links; -q prints enabled or disabled.
func (c *CompatStatusCmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	s, err := b.CompatStatus(context.Background())
	if err != nil {
		return err
	}
	return printCompatStatus(env, s)
}

// CompatEnableCmd turns the forwarding on.
type CompatEnableCmd struct {
	Reauth ReauthFlags `embed:""`
}

func (c *CompatEnableCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run saves compat.enabled as true and prints the status; -q prints
// enabled.
func (c *CompatEnableCmd) Run(env *Env) error {
	return setCompatEnabled(env, &c.Reauth, true)
}

// CompatDisableCmd turns the forwarding off.
type CompatDisableCmd struct {
	Reauth ReauthFlags `embed:""`
}

func (c *CompatDisableCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run saves compat.enabled as false and prints the status; -q prints
// disabled.
func (c *CompatDisableCmd) Run(env *Env) error {
	return setCompatEnabled(env, &c.Reauth, false)
}

// setCompatEnabled saves compat.enabled as enabled, which takes effect from
// the next request, and prints the status.
func setCompatEnabled(env *Env, reauth *ReauthFlags, enabled bool) error {
	b, err := env.Backend(reauth)
	if err != nil {
		return err
	}
	s, err := b.SetCompatEnabled(context.Background(), enabled)
	if err != nil {
		return err
	}
	return printCompatStatus(env, s)
}

// legacyIDShown is the number of characters of a legacy ID that compat
// links shows without --show-ids, at most half of the ID.
const legacyIDShown = 4

// maskLegacyID returns the first characters of the legacy ID id
// (legacyIDShown, at most half of it) followed by an ellipsis.
func maskLegacyID(id string) string {
	r := []rune(id)
	return string(r[:min(legacyIDShown, len(r)/2)]) + "\u2026"
}

// CompatLinksCmd lists the imported links.
type CompatLinksCmd struct {
	localCommand
	Kind    *string `placeholder:"download|hotlink" enum:"download,hotlink" help:"Only the links of this kind"`
	ShowIDs bool    `name:"show-ids" help:"Show the legacy IDs in full (each opens its file: do not share the output)"`
}

// Run prints the table of the imported links with the file each leads to
// ("-" once the file is removed or its link was issued again); -q prints
// their IDs. Since an imported URL opens its file with nothing but its ID,
// every output shortens the IDs (maskLegacyID) unless --show-ids is given.
func (c *CompatLinksCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	kind := ""
	if c.Kind != nil {
		kind = *c.Kind
	}
	list, err := b.CompatLinks(ctx, kind)
	if err != nil {
		return err
	}
	if !c.ShowIDs {
		for i := range list.Items {
			list.Items[i].LegacyID = maskLegacyID(list.Items[i].LegacyID)
		}
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	rows := [][]string{{"KIND", "ID", "FILE", "IMPORTED"}}
	for _, l := range list.Items {
		file := "-"
		if l.FileID != nil {
			file = idText(*l.FileID)
		}
		rows = append(rows, []string{l.Kind, l.LegacyID, file, tableTime(&l.ImportedAt, loc)})
		env.Quiet(l.LegacyID)
	}
	if len(list.Items) == 0 {
		env.Text("No imported links.")
	} else {
		env.Table(rows)
	}
	return env.JSONAt(list, loc)
}
