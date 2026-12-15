package cli

import (
	"context"
	"slices"
	"strconv"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// APIKeyCmd groups the commands that manage the API keys.
type APIKeyCmd struct {
	List   APIKeyListCmd   `cmd:"" help:"List the API keys"`
	Create APIKeyCreateCmd `cmd:"" help:"Create an API key and print it once"`
	Get    APIKeyGetCmd    `cmd:"" help:"Show an API key without its full value"`
	Show   APIKeyShowCmd   `cmd:"" help:"Print the full value of an API key (local mode only)"`
	Rename APIKeyRenameCmd `cmd:"" help:"Rename an API key"`
	Scopes APIKeyScopesCmd `cmd:"" help:"Remove scopes of an API key (to widen the scopes, create a new key)"`
	Expire APIKeyExpireCmd `cmd:"" help:"Bring the expiration of an API key forward"`
	Revoke APIKeyRevokeCmd `cmd:"" help:"Revoke an API key, the keys of a user or every key (the last two in the local mode only)"`
	Delete APIKeyDeleteCmd `cmd:"" help:"Delete an API key"`
}

// apiKeyID reads the ID argument of an API key.
func apiKeyID(arg string) (int64, error) {
	id, ok := parseID(arg)
	if !ok {
		return 0, argumentErrorf("invalid ID %q: give the number of the API key", arg)
	}
	return id, nil
}

// apiKeyPairs returns the rows of one API key.
func apiKeyPairs(k services.APIKey, loc *time.Location) [][2]string {
	return [][2]string{
		{"ID", idText(k.ID)},
		{"Name", k.Name},
		{"Prefix", k.KeyPrefix},
		{"Scopes", joinOrDash(k.Scopes)},
		{"Status", k.Status},
		{"Owner", userLabel(k.User)},
		{"Created via", k.CreatedVia},
		{"Created", tableTime(&k.CreatedAt, loc)},
		{"Expires", tableTime(&k.ExpiresAt, loc)},
		{"Last used", tableTime(k.LastUsedAt, loc)},
		{"Revoked", tableTime(k.RevokedAt, loc)},
	}
}

// APIKeyListCmd lists the API keys.
type APIKeyListCmd struct {
	User *string   `placeholder:"USER" help:"List the keys of this user (administrators; email address or ID)" xor:"owner"`
	All  bool      `help:"List the keys of every user (administrators)" xor:"owner"`
	Page PageFlags `embed:""`
}

// Run prints the keys: those of the caller, of --user, or with --all of
// everyone. The local mode has no caller and needs --user or --all.
func (c *APIKeyListCmd) Run(env *Env) error {
	ctx := context.Background()
	q := services.APIKeyQuery{All: c.All}
	if c.User != nil {
		email, id, err := parseUserArg(*c.User)
		if err != nil {
			return err
		}
		q.UserEmail, q.UserID = email, id
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if b.Mode() == ModeLocal && c.User == nil && !c.All {
		return argumentErrorf("the local mode needs --user or --all")
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.APIKey], error) {
		q.Limit, q.Cursor, q.WithTotal = limit, cursor, total
		res, err := b.ListAPIKeys(ctx, q)
		return page[services.APIKey](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, []string{"ID", "NAME", "PREFIX", "SCOPES", "EXPIRES", "LAST USED", "OWNER"},
		func(k services.APIKey, loc *time.Location) []string {
			return []string{idText(k.ID), k.Name, k.KeyPrefix, joinOrDash(k.Scopes), tableTime(&k.ExpiresAt, loc),
				tableTime(k.LastUsedAt, loc), userLabel(k.User)}
		}, func(k services.APIKey) int64 { return k.ID })
}

// APIKeyCreateCmd creates an API key.
type APIKeyCreateCmd struct {
	Name      string      `arg:"" placeholder:"NAME" help:"Name of the new key"`
	Scope     []string    `placeholder:"S" help:"Scopes of the key, repeated or comma-separated (at least one)"`
	ExpiresIn *string     `name:"expires-in" placeholder:"Nd" help:"Lifetime in days, such as 90d (default: the setting security.api_key_default_days)"`
	User      *string     `placeholder:"USER" help:"Owner of the key, an active user (local mode only, where it is required)"`
	Reauth    ReauthFlags `embed:""`
}

func (c *APIKeyCreateCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run creates the key and prints it with its full value, which no other
// command of the remote mode shows again.
func (c *APIKeyCreateCmd) Run(env *Env) error {
	ctx := context.Background()
	scopes := splitList(c.Scope)
	if len(scopes) == 0 {
		return argumentErrorf("give at least one --scope")
	}
	in := services.APIKeyCreate{Name: services.Value(c.Name), Scopes: services.Value(scopes)}
	if c.ExpiresIn != nil {
		d, err := parseDuration("--expires-in", *c.ExpiresIn, "d")
		if err != nil {
			return err
		}
		in.ExpiresIn = services.Value(int64(d / time.Second))
	}
	if env.Conn.Remote && c.User != nil {
		return argumentErrorf("--user can be used only in the local mode: the owner of the API key owns the new key")
	}
	if !env.Conn.Remote && c.User == nil {
		return argumentErrorf("the local mode needs --user for the owner of the new key")
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if c.User != nil {
		if in.UserID, err = b.UserID(ctx, *c.User); err != nil {
			return err
		}
	}
	k, err := b.CreateAPIKey(ctx, in)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		env.Quiet(k.Key)
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(k, loc)
	}
	env.Text("Created API key %d.", k.ID)
	env.Pairs(apiKeyPairs(k.APIKey, loc))
	env.Text("")
	env.Text("Key: %s", k.Key)
	env.Text("Store the key now; it is not shown again.")
	return nil
}

// APIKeyGetCmd shows an API key.
type APIKeyGetCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the API key"`
}

// Run prints the key without its full value.
func (c *APIKeyGetCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := apiKeyID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	k, err := b.GetAPIKey(ctx, id)
	if err != nil {
		return err
	}
	return printItem(ctx, env, k, idText(k.ID), func(loc *time.Location) [][2]string { return apiKeyPairs(k, loc) })
}

// APIKeyShowCmd prints the full value of an API key.
type APIKeyShowCmd struct {
	localCommand
	ID string `arg:"" placeholder:"ID" help:"ID of the API key"`
}

// Run prints the full value of the key, which is kept while the key is in
// use.
func (c *APIKeyShowCmd) Run(env *Env) error {
	id, err := apiKeyID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	key, err := b.ShowAPIKey(context.Background(), id)
	if err != nil {
		return err
	}
	env.Text("%s", key)
	env.Quiet(key)
	return env.JSON(map[string]any{"id": id, "key": key})
}

// APIKeyRenameCmd renames an API key.
type APIKeyRenameCmd struct {
	ID   string `arg:"" placeholder:"ID" help:"ID of the API key"`
	Name string `arg:"" placeholder:"NAME" help:"New name"`
}

// Run renames the key and prints it.
func (c *APIKeyRenameCmd) Run(env *Env) error {
	return updateAPIKey(env, c.ID, func(context.Context, Backend, int64) (services.APIKeyUpdate, error) {
		return services.APIKeyUpdate{Name: services.Value(c.Name)}, nil
	})
}

// updateAPIKey sends the change that build returns for the key of the ID
// argument arg and prints the key.
func updateAPIKey(env *Env, arg string, build func(context.Context, Backend, int64) (services.APIKeyUpdate, error)) error {
	ctx := context.Background()
	id, err := apiKeyID(arg)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	in, err := build(ctx, b, id)
	if err != nil {
		return err
	}
	k, err := b.UpdateAPIKey(ctx, id, in)
	if err != nil {
		return err
	}
	env.Text("Updated API key %d.", k.ID)
	return printItem(ctx, env, k, idText(k.ID), func(loc *time.Location) [][2]string { return apiKeyPairs(k, loc) })
}

// APIKeyScopesCmd removes scopes of an API key.
type APIKeyScopesCmd struct {
	ID     string   `arg:"" placeholder:"ID" help:"ID of the API key"`
	Remove []string `required:"" placeholder:"S" help:"Scopes to remove, repeated or comma-separated"`
}

// Run reads the scopes of the key and sends the rest without --remove.
func (c *APIKeyScopesCmd) Run(env *Env) error {
	return updateAPIKey(env, c.ID, func(ctx context.Context, b Backend, id int64) (services.APIKeyUpdate, error) {
		k, err := b.GetAPIKey(ctx, id)
		if err != nil {
			return services.APIKeyUpdate{}, err
		}
		remove := splitList(c.Remove)
		for _, s := range remove {
			if !slices.Contains(k.Scopes, s) {
				return services.APIKeyUpdate{}, argumentErrorf("the API key %d does not have the scope %s", id, s)
			}
		}
		rest := []string{}
		for _, s := range k.Scopes {
			if !slices.Contains(remove, s) {
				rest = append(rest, s)
			}
		}
		if len(rest) == 0 {
			return services.APIKeyUpdate{}, argumentErrorf("an API key needs at least one scope: revoke the key instead")
		}
		return services.APIKeyUpdate{Scopes: services.Value(rest)}, nil
	})
}

// APIKeyExpireCmd brings the expiration of an API key forward.
type APIKeyExpireCmd struct {
	ID        string  `arg:"" placeholder:"ID" help:"ID of the API key"`
	ExpiresAt *string `name:"expires-at" placeholder:"T" help:"New expiration: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown" xor:"expiry" required:""`
	ExpiresIn *string `name:"expires-in" placeholder:"D" help:"New lifetime from now: an integer followed by d (days), h (hours) or m (minutes)" xor:"expiry" required:""`
}

// Run sends the new expiration, which the server accepts only when it is
// earlier than the current one.
func (c *APIKeyExpireCmd) Run(env *Env) error {
	return updateAPIKey(env, c.ID, func(ctx context.Context, _ Backend, _ int64) (services.APIKeyUpdate, error) {
		var at time.Time
		if c.ExpiresIn != nil {
			d, err := parseDuration("--expires-in", *c.ExpiresIn, "dhm")
			if err != nil {
				return services.APIKeyUpdate{}, err
			}
			at = time.Now().Add(d)
		} else {
			loc, err := env.Location(ctx)
			if err != nil {
				return services.APIKeyUpdate{}, err
			}
			if at, err = parseExpiry("--expires-at", *c.ExpiresAt, loc); err != nil {
				return services.APIKeyUpdate{}, err
			}
		}
		return services.APIKeyUpdate{ExpiresAt: services.Value(i18n.NewUTCTime(at))}, nil
	})
}

// APIKeyRevokeCmd revokes API keys.
type APIKeyRevokeCmd struct {
	ID   string  `arg:"" optional:"" placeholder:"ID" help:"ID of the API key"`
	All  bool    `help:"Revoke every key in use (local mode only)"`
	User *string `placeholder:"USER" help:"Revoke every key in use of this user (local mode only; email address or ID)"`
	Yes  bool    `short:"y" help:"Do not ask for confirmation (--all and --user)"`
}

// Run revokes the key of ID, or with --all or --user the keys in use after
// the confirmation.
func (c *APIKeyRevokeCmd) Run(env *Env) error {
	ctx := context.Background()
	given := 0
	for _, set := range []bool{c.ID != "", c.All, c.User != nil} {
		if set {
			given++
		}
	}
	if given != 1 {
		return argumentErrorf("give exactly one of ID, --all and --user")
	}
	if c.ID != "" {
		id, err := apiKeyID(c.ID)
		if err != nil {
			return err
		}
		b, err := env.Backend(nil)
		if err != nil {
			return err
		}
		k, err := b.RevokeAPIKey(ctx, id)
		if err != nil {
			return err
		}
		env.Text("Revoked API key %d.", k.ID)
		return printItem(ctx, env, k, idText(k.ID), func(loc *time.Location) [][2]string { return apiKeyPairs(k, loc) })
	}
	if env.Conn.Remote {
		return argumentErrorf("--all and --user can be used only in the local mode")
	}
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	var userID int64
	question := "Revoke every API key in use?"
	if c.User != nil {
		if userID, err = b.UserID(ctx, *c.User); err != nil {
			return err
		}
		question = "Revoke every API key in use of user " + strconv.FormatInt(userID, 10) + "?"
	}
	if err := env.confirm(c.Yes, question); err != nil {
		return err
	}
	n, err := b.RevokeAllAPIKeys(ctx, userID)
	if err != nil {
		return err
	}
	env.Text("Revoked %d API keys.", n)
	env.Quiet(strconv.Itoa(n))
	return env.JSON(map[string]int{"revoked": n})
}

// APIKeyDeleteCmd deletes an API key.
type APIKeyDeleteCmd struct {
	ID  string `arg:"" placeholder:"ID" help:"ID of the API key"`
	Yes bool   `short:"y" help:"Do not ask for confirmation"`
}

// Run deletes the key after the confirmation.
func (c *APIKeyDeleteCmd) Run(env *Env) error {
	id, err := apiKeyID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if err := env.confirm(c.Yes, "Delete the API key "+c.ID+"?"); err != nil {
		return err
	}
	if err := b.DeleteAPIKey(context.Background(), id); err != nil {
		return err
	}
	env.Text("Deleted API key %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"deleted": id})
}
