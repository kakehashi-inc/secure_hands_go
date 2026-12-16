package cli

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"secure_hands/app/modules/services"
)

// RequestReissueLinksCmd gives new URLs to many links at once.
type RequestReissueLinksCmd struct {
	localCommand
	All    bool    `help:"All the links"`
	Shared bool    `help:"The links of the shared area"`
	User   *string `placeholder:"USER" help:"The links that this user owns (not those of the groups of the user), an email address or ID"`
	Group  *string `placeholder:"GROUP" help:"The links that this group owns, a name or ID"`
	Yes    bool    `short:"y" help:"Do not ask for confirmation"`
}

// selects returns the test of the links that the arguments choose, with
// USER and GROUP resolved by b.
func (c *RequestReissueLinksCmd) selects(ctx context.Context, b Backend) (func(services.FileRequest) bool, error) {
	n := 0
	for _, given := range []bool{c.All, c.Shared, c.User != nil, c.Group != nil} {
		if given {
			n++
		}
	}
	if n != 1 {
		return nil, argumentErrorf("give exactly one of --all, --shared, --user and --group")
	}
	switch {
	case c.All:
		return func(services.FileRequest) bool { return true }, nil
	case c.Shared:
		return func(r services.FileRequest) bool { return r.OwnerKind == services.OwnerKindShared }, nil
	case c.User != nil:
		id, err := b.UserID(ctx, *c.User)
		if err != nil {
			return nil, err
		}
		return func(r services.FileRequest) bool { return r.OwnerUser != nil && r.OwnerUser.ID == id }, nil
	}
	id, err := b.GroupID(ctx, *c.Group)
	if err != nil {
		return nil, err
	}
	return func(r services.FileRequest) bool { return r.OwnerGroup != nil && r.OwnerGroup.ID == id }, nil
}

// Run gives each chosen link that is not deleted a new URL after the
// confirmation (one request.link_regenerate each, which also cancels the
// uploads in progress through the old URL) and prints how many.
func (c *RequestReissueLinksCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	chosen, err := c.selects(ctx, b)
	if err != nil {
		return err
	}
	var ids []int64
	q := url.Values{"limit": {strconv.Itoa(services.MaxPageLimit)}}
	for {
		p, err := b.ListFileRequests(ctx, q)
		if err != nil {
			return err
		}
		for _, r := range p.Items {
			if chosen(r) {
				ids = append(ids, r.ID)
			}
		}
		if p.NextCursor == nil {
			break
		}
		q.Set("cursor", *p.NextCursor)
	}
	if len(ids) > 0 {
		question := fmt.Sprintf("Give new URLs to %d link(s)? The URLs given out stop working.", len(ids))
		if err := env.confirm(c.Yes, question); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if _, err := b.RegenerateFileRequestLink(ctx, id); err != nil {
			return err
		}
	}
	env.Text("Gave new URLs to %d link(s).", len(ids))
	env.Quiet(strconv.Itoa(len(ids)))
	return env.JSON(map[string]int{"reissued": len(ids)})
}
