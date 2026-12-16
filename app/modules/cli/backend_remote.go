package cli

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// Messages of the remote mode.
const (
	notLoggedInMessage = "not logged in: run \"" + modules.AppName +
		" remote login URL --api-key-file FILE\", or pass --server and --api-key-file"
	noMeReadWarning = "API key lacks me:read; times are shown and interpreted in UTC"
)

// ReauthFlags are the arguments of the re-authentication that the remote
// mode sends with the important operations: the password of the owner of
// the API key and, when it uses two-factor authentication, a code. Without
// them the password and the code are asked on the terminal. The local mode
// does not re-authenticate and does not use them.
type ReauthFlags struct {
	ReauthPasswordFile *string `name:"reauth-password-file" placeholder:"FILE|-" help:"File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal)"`
	TOTPCode           *string `name:"totp-code" placeholder:"CODE" help:"Two-factor authentication code of the API key owner, for the re-authentication in the remote mode"`
}

// RemoteBackend is the Backend working through the API of a server with an
// API key.
type RemoteBackend struct {
	env    *Env
	client *client.Client
	// reauth gives the re-authentication of the important operations;
	// reauthValue is the value once read.
	reauth      *ReauthFlags
	reauthValue *services.Reauth
	// reauthPassword, when not empty, is the password of the
	// re-authentication, already read by the command.
	reauthPassword string
	// me is the account of the key owner once read; meRead is false
	// until then, and meDenied is set when the key lacks me:read.
	me       services.Me
	meRead   bool
	meDenied bool
}

// OpenRemoteBackend returns the remote backend of the connection that the
// flags of env name: --server with --api-key-file and --ca-file, or else
// the connection saved by "remote login" (cli.json), whose CA file
// --ca-file replaces and whose allow_http --allow-http adds to.
func OpenRemoteBackend(env *Env) (*RemoteBackend, error) {
	var (
		server    *url.URL
		key       string
		caFile    *string
		allowHTTP = env.Conn.AllowHTTP
		caCode    = modules.ExitArgument
	)
	if env.Conn.Server != nil {
		u, err := client.ParseServerURL(*env.Conn.Server)
		if err != nil {
			return nil, argumentErrorf("invalid --server %q: %v", *env.Conn.Server, err)
		}
		server = u
		if key, err = readAPIKeyFile(env, *env.Conn.APIKeyFile); err != nil {
			return nil, err
		}
		caFile = env.Conn.CAFile
	} else {
		path, err := client.ConfigPath()
		if err != nil {
			return nil, err
		}
		cfg, err := client.LoadConfig(path)
		if errors.Is(err, client.ErrNoConfig) {
			return nil, modules.NewExitError(modules.ExitConfig, notLoggedInMessage)
		}
		if err != nil {
			return nil, err
		}
		server, _ = client.ParseServerURL(cfg.Server)
		key, caFile, allowHTTP = cfg.APIKey, cfg.CAFile, allowHTTP || cfg.AllowHTTP
		if env.Conn.CAFile != nil {
			caFile = env.Conn.CAFile
		} else {
			caCode = modules.ExitConfig
		}
	}
	opts := client.Options{Server: server, APIKey: key, AllowHTTP: allowHTTP}
	if caFile != nil {
		pool, err := client.LoadCAPool(*caFile)
		if err != nil {
			return nil, modules.NewExitErrorf(caCode, "cannot use the CA file %s: %v", *caFile, err)
		}
		opts.RootCAs = pool
	}
	c, err := client.New(opts)
	if err != nil {
		return nil, err
	}
	return NewRemoteBackend(env, c), nil
}

// OpenPublicClient returns a client without an API key for the public
// routes of the site at server (its public URL), with the certificate
// authority of --ca-file and the plain HTTP rule with --allow-http of env.
// The saved connection of the remote mode is not used.
func OpenPublicClient(env *Env, server *url.URL) (*client.Client, error) {
	opts := client.Options{Server: server, AllowHTTP: env.Conn.AllowHTTP, Transport: env.PublicTransport}
	if env.Conn.CAFile != nil {
		pool, err := client.LoadCAPool(*env.Conn.CAFile)
		if err != nil {
			return nil, argumentErrorf("cannot use the CA file %s: %v", *env.Conn.CAFile, err)
		}
		opts.RootCAs = pool
	}
	return client.New(opts)
}

// NewRemoteBackend returns the remote backend of env that sends its
// requests with c.
func NewRemoteBackend(env *Env, c *client.Client) *RemoteBackend {
	return &RemoteBackend{env: env, client: c}
}

// readAPIKeyFile reads the API key from the first line of the file at path
// ("-" for the standard input of env), without surrounding spaces. A file
// that cannot be read is ExitFileIO and one that holds no API key
// ExitArgument.
func readAPIKeyFile(env *Env, path string) (string, error) {
	line, err := readFirstLine(env, path)
	if err != nil {
		return "", err
	}
	if !security.ValidAPIKey(line) {
		return "", argumentErrorf("the API key file %s does not hold an API key", fileLabel(path))
	}
	return line, nil
}

// Mode reports ModeRemote.
func (b *RemoteBackend) Mode() Mode { return ModeRemote }

// Close does nothing: the client keeps no state that needs releasing.
func (b *RemoteBackend) Close() {}

// Client returns the client of the backend.
func (b *RemoteBackend) Client() *client.Client { return b.client }

// do sends one request.
func (b *RemoteBackend) do(ctx context.Context, req client.Request, out any) (*client.Response, error) {
	return b.client.Do(ctx, req, out)
}

// get sends GET path with query.
func (b *RemoteBackend) get(ctx context.Context, path string, query url.Values, out any) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodGet, Path: path, Query: query}, out)
	return err
}

// owner returns the account of the key owner (GET /me, once), and false
// when the key lacks me:read.
func (b *RemoteBackend) owner(ctx context.Context) (services.Me, bool, error) {
	if !b.meRead {
		err := b.get(client.Auxiliary(ctx), "/me", nil, &b.me)
		if lacksScope(err) {
			b.meDenied = true
		} else if err != nil {
			return services.Me{}, false, err
		}
		b.meRead = true
	}
	return b.me, !b.meDenied, nil
}

// lacksScope reports whether err is insufficient_scope.
func lacksScope(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Code == services.CodeInsufficientScope
}

// Location returns the time zone of the key owner, or UTC with the WARN
// noMeReadWarning when the key lacks me:read.
func (b *RemoteBackend) Location(ctx context.Context) (*time.Location, error) {
	me, ok, err := b.owner(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		slog.Warn(noMeReadWarning)
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(me.Timezone)
	if err != nil {
		return time.UTC, nil
	}
	return loc, nil
}

// IsAdmin reports whether the key owner is an administrator (false when the
// key lacks me:read).
func (b *RemoteBackend) IsAdmin(ctx context.Context) (bool, error) {
	me, ok, err := b.owner(ctx)
	return ok && me.Role == models.RoleAdmin, err
}

// UserID resolves USER for a path of the API: an id is used as it is; an
// email address is the key owner when it is the owner's, else found in the
// user list for an administrator, else looked up (GET /users/lookup).
func (b *RemoteBackend) UserID(ctx context.Context, arg string) (int64, error) {
	email, id, err := parseUserArg(arg)
	if err != nil || id != 0 {
		return id, err
	}
	ctx = client.Auxiliary(ctx)
	me, ok, err := b.owner(ctx)
	if err != nil {
		return 0, err
	}
	if ok && me.Email == email {
		return me.ID, nil
	}
	if ok && me.Role == models.RoleAdmin {
		q := url.Values{"q": {email}, "limit": {strconv.Itoa(services.MaxPageLimit)}}
		for {
			var page services.AdminUserPage
			if err := b.get(ctx, "/users", q, &page); err != nil {
				return 0, err
			}
			for _, u := range page.Items {
				if u.Email != nil && *u.Email == email {
					return u.ID, nil
				}
			}
			if page.NextCursor == nil {
				return 0, userNotFound(arg)
			}
			q.Set("cursor", *page.NextCursor)
		}
	}
	var found services.UserLookup
	if err := b.get(ctx, "/users/lookup", url.Values{"email": {email}}, &found); err != nil {
		if isNotFound(err) {
			return 0, userNotFound(arg)
		}
		return 0, err
	}
	return found.ID, nil
}

// GroupID resolves GROUP: an id is used as it is; a name is one of the key
// owner's groups (GET /me/groups), else found in the group list for an
// administrator, else looked up (GET /groups/lookup).
func (b *RemoteBackend) GroupID(ctx context.Context, arg string) (int64, error) {
	fold, id, err := parseGroupArg(arg)
	if err != nil || id != 0 {
		return id, err
	}
	ctx = client.Auxiliary(ctx)
	var mine services.MyGroupList
	switch err := b.get(ctx, "/me/groups", nil, &mine); {
	case err == nil:
		for _, g := range mine.Items {
			if services.FoldName(g.Name) == fold {
				return g.ID, nil
			}
		}
	case !lacksScope(err):
		return 0, err
	}
	admin, err := b.IsAdmin(ctx)
	if err != nil {
		return 0, err
	}
	if admin {
		q := url.Values{"q": {arg}, "limit": {strconv.Itoa(services.MaxPageLimit)}}
		for {
			var page services.GroupPage
			if err := b.get(ctx, "/groups", q, &page); err != nil {
				return 0, err
			}
			for _, g := range page.Items {
				if g.DeletedAt == nil && services.FoldName(g.Name) == fold {
					return g.ID, nil
				}
			}
			if page.NextCursor == nil {
				return 0, groupNotFound(arg)
			}
			q.Set("cursor", *page.NextCursor)
		}
	}
	var found services.GroupLookup
	if err := b.get(ctx, "/groups/lookup", url.Values{"name": {arg}}, &found); err != nil {
		if isNotFound(err) {
			return 0, groupNotFound(arg)
		}
		return 0, err
	}
	return found.ID, nil
}

// isNotFound reports whether err is not_found.
func isNotFound(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Code == services.CodeNotFound
}

// reauthentication returns the re-authentication of the key owner, read
// once: the password that the command read, or else the one from
// --reauth-password-file or the terminal, and the code from --totp-code
// or, when the owner uses two-factor authentication (or the key cannot
// tell), from the terminal. Without a file and a terminal it is an
// ExitError with ExitArgument.
func (b *RemoteBackend) reauthentication(ctx context.Context) (*services.Reauth, error) {
	if b.reauthValue != nil {
		return b.reauthValue, nil
	}
	flags := b.reauth
	if flags == nil {
		flags = &ReauthFlags{}
	}
	r := &services.Reauth{}
	switch {
	case b.reauthPassword != "":
		r.Password = b.reauthPassword
	case flags.ReauthPasswordFile != nil:
		p, err := readPasswordFile(b.env, *flags.ReauthPasswordFile)
		if err != nil {
			return nil, err
		}
		r.Password = p
	case b.env.Interactive():
		p, err := b.env.askSecret("Password of the API key owner (re-authentication): ")
		if err != nil {
			return nil, err
		}
		r.Password = p
	default:
		return nil, argumentErrorf("this operation needs the password of the API key owner: pass --reauth-password-file or run it on a terminal")
	}
	switch {
	case flags.TOTPCode != nil:
		r.TOTPCode = *flags.TOTPCode
	case b.env.Interactive():
		me, ok, err := b.owner(ctx)
		if err != nil {
			return nil, err
		}
		if !ok || me.TOTPEnabled {
			label := "Two-factor authentication code: "
			if !ok {
				label = "Two-factor authentication code (empty when not enabled): "
			}
			code, err := b.env.askSecret(label)
			if err != nil {
				return nil, err
			}
			r.TOTPCode = code
		}
	}
	b.reauthValue = r
	return r, nil
}

// critical sends req, an important operation, with the re-authentication:
// in the body member reauth through setBody, or in the X-SH-Reauth header
// when setBody is nil.
func (b *RemoteBackend) critical(ctx context.Context, req client.Request, setBody func(*services.Reauth), out any) (*client.Response, error) {
	r, err := b.reauthentication(ctx)
	if err != nil {
		return nil, err
	}
	if setBody != nil {
		setBody(r)
	} else {
		req.Reauth = r
	}
	return b.do(ctx, req, out)
}

// pageQuery returns the query parameters of a page.
func pageQuery(limit int, cursor string, withTotal bool) url.Values {
	q := url.Values{}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if withTotal {
		q.Set("with_total", "true")
	}
	return q
}

// idPath returns prefix + "/" + id + suffix.
func idPath(prefix string, id int64, suffix string) string {
	return prefix + "/" + strconv.FormatInt(id, 10) + suffix
}

func (b *RemoteBackend) ListUsers(ctx context.Context, q services.UserQuery) (services.AdminUserPage, error) {
	query := pageQuery(q.Limit, q.Cursor, q.WithTotal)
	if q.Deleted {
		query.Set("deleted", "true")
	}
	if q.Q != "" {
		query.Set("q", q.Q)
	}
	var page services.AdminUserPage
	err := b.get(ctx, "/users", query, &page)
	return page, err
}

func (b *RemoteBackend) GetUser(ctx context.Context, id int64) (services.AdminUserDetail, error) {
	var u services.AdminUserDetail
	err := b.get(ctx, idPath("/users", id, ""), nil, &u)
	return u, err
}

func (b *RemoteBackend) LookupUser(ctx context.Context, email string) (services.UserLookup, error) {
	var u services.UserLookup
	err := b.get(ctx, "/users/lookup", url.Values{"email": {email}}, &u)
	return u, err
}

func (b *RemoteBackend) CreateUser(ctx context.Context, in services.UserCreate) (services.UserCreated, error) {
	var u services.UserCreated
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/users", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &u)
	return u, err
}

func (b *RemoteBackend) UpdateUser(ctx context.Context, id int64, in services.UserUpdate) (services.AdminUserDetail, error) {
	var u services.AdminUserDetail
	req := client.Request{Method: http.MethodPatch, Path: idPath("/users", id, ""), Body: &in}
	var err error
	if in.Email.Set || in.Role.Set {
		_, err = b.critical(ctx, req, func(r *services.Reauth) { in.Reauth = r }, &u)
	} else {
		_, err = b.do(ctx, req, &u)
	}
	return u, err
}

func (b *RemoteBackend) SetUserPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error) {
	in := services.PermissionsInput{Permissions: services.Value(perms)}
	var p services.Permissions
	_, err := b.critical(ctx, client.Request{Method: http.MethodPut, Path: idPath("/users", id, "/permissions"), Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &p)
	return p, err
}

func (b *RemoteBackend) ReissuePassword(ctx context.Context, id int64, in services.PasswordReissue) (services.GeneratedPassword, error) {
	var p services.GeneratedPassword
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: idPath("/users", id, "/password-reissue"), Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &p)
	return p, err
}

func (b *RemoteBackend) ListUserSessions(ctx context.Context, id int64) (services.SessionList, error) {
	var list services.SessionList
	err := b.get(ctx, idPath("/users", id, "/sessions"), nil, &list)
	return list, err
}

func (b *RemoteBackend) RevokeUserSessions(ctx context.Context, id int64) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/users", id, "/sessions")}, nil)
	return err
}

func (b *RemoteBackend) ResetUserTOTP(ctx context.Context, id int64) error {
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: idPath("/users", id, "/totp-reset")}, nil, nil)
	return err
}

func (b *RemoteBackend) DeleteUser(ctx context.Context, id int64, in services.UserDelete) error {
	q := ownedQuery("files", in.Files, in.ToUserID, in.ToUserEmail, in.ToGroupID, in.Received, in.AcceptE2ELoss)
	_, err := b.critical(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/users", id, ""), Query: q}, nil, nil)
	return err
}

// ownedQuery returns the query of DELETE /users/{id} and DELETE
// /groups/{id}: how to handle what is owned (under name), the destination,
// the received files and the acceptance of the loss.
func ownedQuery(name, owned string, toUserID int64, toUserEmail string, toGroupID int64, received string, accept bool) url.Values {
	q := url.Values{}
	if owned != "" {
		q.Set(name, owned)
	}
	if toUserID != 0 {
		q.Set("to_user_id", strconv.FormatInt(toUserID, 10))
	}
	if toUserEmail != "" {
		q.Set("to_user_email", toUserEmail)
	}
	if toGroupID != 0 {
		q.Set("to_group_id", strconv.FormatInt(toGroupID, 10))
	}
	if received != "" {
		q.Set("received", received)
	}
	if accept {
		q.Set("accept_e2e_loss", "true")
	}
	return q
}

func (b *RemoteBackend) ListGroups(ctx context.Context, q services.GroupQuery) (services.GroupPage, error) {
	query := pageQuery(q.Limit, q.Cursor, q.WithTotal)
	if q.Deleted {
		query.Set("deleted", "true")
	}
	if q.Q != "" {
		query.Set("q", q.Q)
	}
	var page services.GroupPage
	err := b.get(ctx, "/groups", query, &page)
	return page, err
}

func (b *RemoteBackend) GetGroup(ctx context.Context, id int64) (services.GroupDetail, error) {
	var g services.GroupDetail
	err := b.get(ctx, idPath("/groups", id, ""), nil, &g)
	return g, err
}

func (b *RemoteBackend) LookupGroup(ctx context.Context, name string) (services.GroupLookup, error) {
	var g services.GroupLookup
	err := b.get(ctx, "/groups/lookup", url.Values{"name": {name}}, &g)
	return g, err
}

func (b *RemoteBackend) CreateGroup(ctx context.Context, in services.GroupCreate) (services.GroupDetail, error) {
	var g services.GroupDetail
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/groups", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &g)
	return g, err
}

func (b *RemoteBackend) UpdateGroup(ctx context.Context, id int64, in services.GroupUpdate) (services.GroupDetail, error) {
	var g services.GroupDetail
	_, err := b.do(ctx, client.Request{Method: http.MethodPatch, Path: idPath("/groups", id, ""), Body: &in}, &g)
	return g, err
}

func (b *RemoteBackend) SetGroupPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error) {
	in := services.PermissionsInput{Permissions: services.Value(perms)}
	var p services.Permissions
	_, err := b.critical(ctx, client.Request{Method: http.MethodPut, Path: idPath("/groups", id, "/permissions"), Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &p)
	return p, err
}

func (b *RemoteBackend) ListGroupMembers(ctx context.Context, id int64, q services.GroupMemberQuery) (services.GroupMemberPage, error) {
	var page services.GroupMemberPage
	err := b.get(ctx, idPath("/groups", id, "/members"), pageQuery(q.Limit, q.Cursor, q.WithTotal), &page)
	return page, err
}

func (b *RemoteBackend) AddGroupMember(ctx context.Context, id int64, in services.GroupMemberAdd) (services.GroupMember, error) {
	var m services.GroupMember
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: idPath("/groups", id, "/members"), Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &m)
	return m, err
}

func (b *RemoteBackend) RemoveGroupMember(ctx context.Context, id, userID int64, acceptE2ELoss bool) error {
	var q url.Values
	if acceptE2ELoss {
		q = url.Values{"accept_e2e_loss": {"true"}}
	}
	_, err := b.critical(ctx, client.Request{
		Method: http.MethodDelete, Path: idPath("/groups", id, "/members/"+strconv.FormatInt(userID, 10)), Query: q,
	}, nil, nil)
	return err
}

func (b *RemoteBackend) DeleteGroup(ctx context.Context, id int64, in services.GroupDelete) error {
	q := ownedQuery("items", in.Items, in.ToUserID, in.ToUserEmail, in.ToGroupID, in.Received, in.AcceptE2ELoss)
	_, err := b.critical(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/groups", id, ""), Query: q}, nil, nil)
	return err
}

func (b *RemoteBackend) ListAPIKeys(ctx context.Context, q services.APIKeyQuery) (services.APIKeyPage, error) {
	query := pageQuery(q.Limit, q.Cursor, q.WithTotal)
	if q.UserID != 0 {
		query.Set("user_id", strconv.FormatInt(q.UserID, 10))
	}
	if q.UserEmail != "" {
		query.Set("user_email", q.UserEmail)
	}
	if q.All {
		query.Set("all", "true")
	}
	var page services.APIKeyPage
	err := b.get(ctx, "/api-keys", query, &page)
	return page, err
}

func (b *RemoteBackend) GetAPIKey(ctx context.Context, id int64) (services.APIKey, error) {
	var k services.APIKey
	err := b.get(ctx, idPath("/api-keys", id, ""), nil, &k)
	return k, err
}

func (b *RemoteBackend) CreateAPIKey(ctx context.Context, in services.APIKeyCreate) (services.APIKeyCreated, error) {
	var k services.APIKeyCreated
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/api-keys", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &k)
	return k, err
}

func (b *RemoteBackend) UpdateAPIKey(ctx context.Context, id int64, in services.APIKeyUpdate) (services.APIKey, error) {
	var k services.APIKey
	_, err := b.do(ctx, client.Request{Method: http.MethodPatch, Path: idPath("/api-keys", id, ""), Body: &in}, &k)
	return k, err
}

func (b *RemoteBackend) RevokeAPIKey(ctx context.Context, id int64) (services.APIKey, error) {
	var k services.APIKey
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/api-keys", id, "/revoke")}, &k)
	return k, err
}

func (b *RemoteBackend) DeleteAPIKey(ctx context.Context, id int64) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/api-keys", id, "")}, nil)
	return err
}

func (b *RemoteBackend) SystemInfo(ctx context.Context) (services.SystemInfo, error) {
	return b.client.SystemInfo(ctx)
}

func (b *RemoteBackend) SystemConfig(ctx context.Context) (services.SystemConfig, error) {
	var cfg services.SystemConfig
	err := b.get(ctx, "/system/config", nil, &cfg)
	return cfg, err
}

func (b *RemoteBackend) ListTimezones(ctx context.Context) (services.Timezones, error) {
	var tz services.Timezones
	err := b.get(ctx, "/system/timezones", nil, &tz)
	return tz, err
}

func (b *RemoteBackend) OpenAPI(ctx context.Context) ([]byte, error) {
	var raw []byte
	err := b.get(ctx, "/openapi.json", nil, &raw)
	return raw, err
}

// GetMe returns the account of the key owner and its row version.
func (b *RemoteBackend) GetMe(ctx context.Context) (services.Me, int64, error) {
	var me services.Me
	resp, err := b.do(ctx, client.Request{Method: http.MethodGet, Path: "/me"}, &me)
	if err != nil {
		return me, 0, err
	}
	return me, resp.ETag(), nil
}

// UpdateMe changes the account of the key owner; etag, when not 0, is sent
// in If-Match.
func (b *RemoteBackend) UpdateMe(ctx context.Context, in services.MeUpdate, etag int64) (services.Me, error) {
	req := client.Request{Method: http.MethodPatch, Path: "/me", Body: &in}
	if etag != 0 {
		req.IfMatch = services.ETag(etag)
	}
	var me services.Me
	_, err := b.do(ctx, req, &me)
	return me, err
}

// ChangePassword changes the password of the key owner.
func (b *RemoteBackend) ChangePassword(ctx context.Context, in services.PasswordChange) error {
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/password", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, nil)
	return err
}

// StartTOTPSetup starts the two-factor enrollment of the key owner and
// returns the new secret.
func (b *RemoteBackend) StartTOTPSetup(ctx context.Context) (services.TOTPSetup, error) {
	var in services.ReauthOnly
	var setup services.TOTPSetup
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/totp/setup", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &setup)
	return setup, err
}

// EnableTOTP finishes the two-factor enrollment of the key owner with a
// code of the new secret and returns the recovery codes.
func (b *RemoteBackend) EnableTOTP(ctx context.Context, code string) (services.RecoveryCodes, error) {
	in := services.TOTPEnableInput{Code: services.Value(code)}
	var codes services.RecoveryCodes
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/totp/enable", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &codes)
	return codes, err
}

// DisableTOTP turns off two-factor authentication of the key owner.
func (b *RemoteBackend) DisableTOTP(ctx context.Context) error {
	var in services.ReauthOnly
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/totp/disable", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, nil)
	return err
}

// RegenerateRecoveryCodes replaces the recovery codes of the key owner and
// returns the new ones.
func (b *RemoteBackend) RegenerateRecoveryCodes(ctx context.Context) (services.RecoveryCodes, error) {
	var in services.ReauthOnly
	var codes services.RecoveryCodes
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/totp/recovery-codes", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &codes)
	return codes, err
}

// RequestEmailChange starts the change of the email address of the key
// owner.
func (b *RemoteBackend) RequestEmailChange(ctx context.Context, email string) (services.EmailChangePending, error) {
	in := services.EmailChangeInput{Email: services.Value(email)}
	var p services.EmailChangePending
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/me/email-change", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &p)
	return p, err
}

// VerifyEmailChange confirms the pending change of the email address with
// the code sent to the new address and returns the account.
func (b *RemoteBackend) VerifyEmailChange(ctx context.Context, code string) (services.Me, error) {
	var me services.Me
	in := services.EmailChangeVerify{Code: services.Value(code)}
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/me/email-change/verify", Body: in}, &me)
	return me, err
}

// CancelEmailChange cancels the pending change of the email address.
func (b *RemoteBackend) CancelEmailChange(ctx context.Context) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: "/me/email-change"}, nil)
	return err
}

// ListMyGroups returns the groups of the key owner.
func (b *RemoteBackend) ListMyGroups(ctx context.Context) (services.MyGroupList, error) {
	var list services.MyGroupList
	err := b.get(ctx, "/me/groups", nil, &list)
	return list, err
}

// ListMySessions returns the browser sessions of the key owner.
func (b *RemoteBackend) ListMySessions(ctx context.Context) (services.SessionList, error) {
	var list services.SessionList
	err := b.get(ctx, "/me/sessions", nil, &list)
	return list, err
}

// RevokeMySession removes the browser session with id of the key owner.
func (b *RemoteBackend) RevokeMySession(ctx context.Context, id int64) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/me/sessions", id, "")}, nil)
	return err
}

// RevokeMySessions removes every browser session of the key owner.
func (b *RemoteBackend) RevokeMySessions(ctx context.Context) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: "/me/sessions"}, nil)
	return err
}

// embeddedOpenAPI returns the API description embedded in this executable.
func embeddedOpenAPI() ([]byte, error) {
	if modules.APIFS == nil {
		return nil, modules.NewExitError(modules.ExitGeneral, "the API description is not embedded in this executable")
	}
	raw, err := fs.ReadFile(modules.APIFS, modules.OpenAPIFile)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitGeneral, "cannot read the embedded API description: %v", err)
	}
	return raw, nil
}
