package cli

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// MeFiltersCmd groups the commands on the saved filters of the file list.
type MeFiltersCmd struct {
	List   MeFiltersListCmd   `cmd:"" help:"List your saved filters of the file list"`
	Save   MeFiltersSaveCmd   `cmd:"" help:"Save conditions of the file list under a name (file list --filter NAME uses them)"`
	Rename MeFiltersRenameCmd `cmd:"" help:"Rename a saved filter"`
	Delete MeFiltersDeleteCmd `cmd:"" help:"Delete a saved filter"`
}

// savedFilterNamed returns the saved filter of list that arg names: its
// name (compared in NFC without surrounding spaces), or else its ID.
func savedFilterNamed(list services.SavedFilterList, arg string) (services.SavedFilter, error) {
	name := strings.TrimSpace(norm.NFC.String(arg))
	if i := slices.IndexFunc(list.Items, func(f services.SavedFilter) bool { return f.Name == name }); i >= 0 {
		return list.Items[i], nil
	}
	if id, ok := parseID(arg); ok {
		if i := slices.IndexFunc(list.Items, func(f services.SavedFilter) bool { return f.ID == id }); i >= 0 {
			return list.Items[i], nil
		}
	}
	return services.SavedFilter{}, argumentErrorf("no saved filter is named %q (me filters list)", arg)
}

// findSavedFilter returns the saved filter that arg names; reading the
// list to find it is an auxiliary request.
func findSavedFilter(ctx context.Context, b *RemoteBackend, arg string) (services.SavedFilter, error) {
	list, err := b.ListSavedFilters(client.Auxiliary(ctx))
	if err != nil {
		return services.SavedFilter{}, err
	}
	return savedFilterNamed(list, arg)
}

// MeFiltersListCmd lists the saved filters.
type MeFiltersListCmd struct {
	remoteCommand
}

// Run prints the saved filters.
func (c *MeFiltersListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	list, err := b.ListSavedFilters(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		for _, f := range list.Items {
			env.Quiet(idText(f.ID))
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(list, loc)
	}
	rows := [][]string{{"ID", "NAME", "CONDITIONS", "UPDATED"}}
	for _, f := range list.Items {
		rows = append(rows, []string{idText(f.ID), f.Name, valueOrDash(f.Query), tableTime(&f.UpdatedAt, loc)})
	}
	env.Table(rows)
	return nil
}

// printSavedFilter prints one saved filter.
func printSavedFilter(ctx context.Context, env *Env, f services.SavedFilter) error {
	return printItem(ctx, env, f, idText(f.ID), func(loc *time.Location) [][2]string {
		return [][2]string{
			{"ID", idText(f.ID)},
			{"Name", f.Name},
			{"Conditions", valueOrDash(f.Query)},
			{"Created", tableTime(&f.CreatedAt, loc)},
			{"Updated", tableTime(&f.UpdatedAt, loc)},
		}
	})
}

// MeFiltersSaveCmd saves conditions of the file list.
type MeFiltersSaveCmd struct {
	remoteCommand
	Name       string          `arg:"" placeholder:"NAME" help:"Name of the saved filter"`
	Conditions FileFilterFlags `embed:""`
}

// Run saves the conditions given.
func (c *MeFiltersSaveCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	q, err := c.Conditions.query(ctx, b, url.Values{})
	if err != nil {
		return err
	}
	if len(q) == 0 {
		return argumentErrorf("give at least one condition of the file list")
	}
	f, err := b.CreateSavedFilter(ctx, services.SavedFilterInput{Name: services.Value(c.Name), Query: services.Value(q.Encode())})
	if err != nil {
		return err
	}
	return printSavedFilter(ctx, env, f)
}

// MeFiltersRenameCmd renames a saved filter.
type MeFiltersRenameCmd struct {
	remoteCommand
	Filter string `arg:"" placeholder:"NAME|ID" help:"Name or ID of the saved filter"`
	Name   string `arg:"" placeholder:"NEW_NAME" help:"New name"`
}

// Run renames the filter; a change made meanwhile by another device fails
// with the precondition of its ETag.
func (c *MeFiltersRenameCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	cur, err := findSavedFilter(ctx, b, c.Filter)
	if err != nil {
		return err
	}
	f, err := b.UpdateSavedFilter(ctx, cur.ID, services.SavedFilterInput{Name: services.Value(c.Name)}, cur.ETag)
	if err != nil {
		return err
	}
	return printSavedFilter(ctx, env, f)
}

// MeFiltersDeleteCmd deletes a saved filter.
type MeFiltersDeleteCmd struct {
	remoteCommand
	Filter string `arg:"" placeholder:"NAME|ID" help:"Name or ID of the saved filter"`
	Yes    bool   `short:"y" help:"Do not ask for confirmation"`
}

// Run deletes the filter after the confirmation.
func (c *MeFiltersDeleteCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	cur, err := findSavedFilter(ctx, b, c.Filter)
	if err != nil {
		return err
	}
	if err := env.confirm(c.Yes, "Delete the saved filter "+cur.Name+"?"); err != nil {
		return err
	}
	if err := b.DeleteSavedFilter(ctx, cur.ID, cur.ETag); err != nil {
		return err
	}
	env.Text("Deleted the saved filter %s.", cur.Name)
	env.Quiet(idText(cur.ID))
	return env.JSON(map[string]int64{"deleted": cur.ID})
}
