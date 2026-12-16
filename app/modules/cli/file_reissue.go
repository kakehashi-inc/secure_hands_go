package cli

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"secure_hands/app/modules/services"
)

// FileReissueLinksCmd gives new links to many files at once.
type FileReissueLinksCmd struct {
	localCommand
	All    bool    `help:"All the files"`
	Shared bool    `help:"The files of the shared area"`
	User   *string `placeholder:"USER" help:"The files that this user owns (not those of the groups of the user), an email address or ID"`
	Group  *string `placeholder:"GROUP" help:"The files that this group owns, a name or ID"`
	Yes    bool    `short:"y" help:"Do not ask for confirmation"`
}

// Run gives each chosen file that is not deleted a new download link, and
// a new hotlink when it has one, after the confirmation (one
// file.link_regenerate each), and prints how many files. Received files
// have no links and are never chosen.
func (c *FileReissueLinksCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	chosen, err := chooseOwners(ctx, b, c.All, c.Shared, c.User, c.Group)
	if err != nil {
		return err
	}
	var files []services.File
	q := url.Values{"limit": {strconv.Itoa(services.MaxPageLimit)}}
	for {
		p, err := b.ListFiles(ctx, q)
		if err != nil {
			return err
		}
		for _, f := range p.Items {
			if !f.Received && chosen(f.OwnerKind, f.OwnerUser, f.OwnerGroup) {
				files = append(files, f)
			}
		}
		if p.NextCursor == nil {
			break
		}
		q.Set("cursor", *p.NextCursor)
	}
	if len(files) > 0 {
		question := fmt.Sprintf("Give new links to %d file(s)? The links given out stop working.", len(files))
		if err := env.confirm(c.Yes, question); err != nil {
			return err
		}
	}
	for _, f := range files {
		in := services.RegenerateLinks{Share: services.Value(true)}
		if f.HotlinkURL != nil {
			in.Hotlink = services.Value(true)
		}
		if _, err := b.RegenerateLinks(ctx, f.ID, in); err != nil {
			return err
		}
	}
	env.Text("Gave new links to %d file(s).", len(files))
	env.Quiet(strconv.Itoa(len(files)))
	return env.JSON(map[string]int{"reissued": len(files)})
}
