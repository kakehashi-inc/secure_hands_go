package cli

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"

	"secure_hands/app/modules/client"
	"secure_hands/app/modules/security"
)

// RemoteCmd groups the commands that manage the saved connection of the
// remote mode (cli.json). They take no --remote.
type RemoteCmd struct {
	Login  RemoteLoginCmd  `cmd:"" help:"Check and save the site and the API key that --remote uses"`
	Logout RemoteLogoutCmd `cmd:"" help:"Remove the saved site and API key"`
	Status RemoteStatusCmd `cmd:"" help:"Show the saved site and check the connection"`
}

// loginFlagsMessage rejects the flags of remote login on logout and status.
const loginFlagsMessage = "--api-key-file, --ca-file and --allow-http are used only by remote login"

// connection is the JSON result of remote login and status.
type connection struct {
	Server        string  `json:"server"`
	KeyPrefix     string  `json:"key_prefix"`
	CAFile        *string `json:"ca_file"`
	AllowHTTP     bool    `json:"allow_http"`
	ServerVersion string  `json:"server_version"`
	// UserEmail is the owner of the API key, null when the key lacks
	// me:read.
	UserEmail *string `json:"user_email"`
	Config    string  `json:"config"`
}

// pairs returns the rows of the connection.
func (c connection) pairs() [][2]string {
	ca, user := "-", "unknown (the API key lacks me:read; dates are in UTC)"
	if c.CAFile != nil {
		ca = *c.CAFile
	}
	if c.UserEmail != nil {
		user = *c.UserEmail
	}
	return [][2]string{
		{"Server", c.Server},
		{"API key", c.KeyPrefix + "..."},
		{"CA file", ca},
		{"Allow HTTP", onOff(c.AllowHTTP)},
		{"Server version", c.ServerVersion},
		{"User", user},
		{"Config file", c.Config},
	}
}

// check reads the version of the server and the owner of the key through b
// into c. Both requests are auxiliary: they check the connection.
func (c *connection) check(ctx context.Context, b *RemoteBackend) error {
	ctx = client.Auxiliary(ctx)
	info, err := b.client.SystemInfo(ctx)
	if err != nil {
		return err
	}
	c.ServerVersion = info.Version
	me, ok, err := b.owner(ctx)
	if err != nil {
		return err
	}
	if ok {
		c.UserEmail = &me.Email
	} else {
		slog.Warn(noMeReadWarning)
	}
	return nil
}

// print writes the connection after the text line head.
func (c connection) print(env *Env, head string) error {
	env.Text("%s", head)
	env.Pairs(c.pairs())
	env.Quiet(c.Server)
	return env.JSON(c)
}

// RemoteLoginCmd checks and saves the connection of the remote mode.
type RemoteLoginCmd struct {
	URL string `arg:"" placeholder:"URL" help:"Public URL of the site, such as https://files.example.com"`
}

func (*RemoteLoginCmd) modeRule() modeRule { return connectionCommand }

// Help returns the detailed help of remote login.
func (*RemoteLoginCmd) Help() string {
	return "Pass the API key with --api-key-file FILE|- or type it on the terminal, a certificate authority " +
		"with --ca-file, and accept plain HTTP to a host that is not a loopback address with --allow-http. " +
		"Dates are shown and read in your time zone only when the API key has the me:read scope; " +
		"without it they are in UTC."
}

// Run reads the API key, checks that the site answers to it (its version
// and the owner of the key), and saves the site, the key, the CA file and
// --allow-http in cli.json (mode 0600), replacing what was saved.
func (c *RemoteLoginCmd) Run(env *Env) error {
	ctx := context.Background()
	server, err := client.ParseServerURL(c.URL)
	if err != nil {
		return argumentErrorf("invalid URL %q: %v", c.URL, err)
	}
	var key string
	switch {
	case env.Conn.APIKeyFile != nil:
		if key, err = readAPIKeyFile(env, *env.Conn.APIKeyFile); err != nil {
			return err
		}
	case env.Interactive():
		answer, err := env.askSecret("API key: ")
		if err != nil {
			return cancelled(err)
		}
		if key = strings.TrimSpace(answer); !security.ValidAPIKey(key) {
			return argumentErrorf("this is not an API key")
		}
	default:
		return argumentErrorf("give the API key with --api-key-file FILE|- or run on a terminal")
	}
	opts := client.Options{Server: server, APIKey: key, AllowHTTP: env.Conn.AllowHTTP}
	var caFile *string
	if env.Conn.CAFile != nil {
		abs, err := filepath.Abs(*env.Conn.CAFile)
		if err != nil {
			return argumentErrorf("invalid --ca-file %q: %v", *env.Conn.CAFile, err)
		}
		if opts.RootCAs, err = client.LoadCAPool(abs); err != nil {
			return argumentErrorf("cannot use the CA file %s: %v", abs, err)
		}
		caFile = &abs
	}
	cl, err := client.New(opts)
	if err != nil {
		return err
	}
	path, err := client.ConfigPath()
	if err != nil {
		return err
	}
	conn := connection{Server: server.String(), KeyPrefix: security.ShownAPIKey(key), CAFile: caFile, AllowHTTP: env.Conn.AllowHTTP, Config: path}
	if err := conn.check(ctx, NewRemoteBackend(env, cl)); err != nil {
		return err
	}
	cfg := &client.Config{Server: conn.Server, APIKey: key, CAFile: caFile, AllowHTTP: env.Conn.AllowHTTP}
	if err := client.SaveConfig(path, cfg); err != nil {
		return err
	}
	return conn.print(env, "Logged in. --remote now uses this site:")
}

// RemoteLogoutCmd removes the saved connection.
type RemoteLogoutCmd struct{}

func (*RemoteLogoutCmd) modeRule() modeRule { return connectionCommand }

// Run removes cli.json; without one it reports that nothing was saved.
func (c *RemoteLogoutCmd) Run(env *Env) error {
	if err := rejectLoginFlags(env); err != nil {
		return err
	}
	path, err := client.ConfigPath()
	if err != nil {
		return err
	}
	removed, err := client.RemoveConfig(path)
	if err != nil {
		return err
	}
	if removed {
		env.Text("Logged out: removed %s.", path)
	} else {
		env.Text("Not logged in; nothing to remove.")
	}
	env.Quiet(path)
	return env.JSON(map[string]any{"config": path, "removed": removed})
}

// rejectLoginFlags rejects the flags of remote login.
func rejectLoginFlags(env *Env) error {
	if env.Conn.APIKeyFile != nil || env.Conn.CAFile != nil || env.Conn.AllowHTTP {
		return argumentErrorf("%s", loginFlagsMessage)
	}
	return nil
}

// RemoteStatusCmd shows and checks the saved connection.
type RemoteStatusCmd struct{}

func (*RemoteStatusCmd) modeRule() modeRule { return connectionCommand }

// Run prints the saved connection after checking that the site answers to
// the key. Without a saved connection it is an ExitError with ExitConfig.
func (c *RemoteStatusCmd) Run(env *Env) error {
	ctx := context.Background()
	if err := rejectLoginFlags(env); err != nil {
		return err
	}
	path, err := client.ConfigPath()
	if err != nil {
		return err
	}
	b, err := OpenRemoteBackend(env)
	if err != nil {
		return err
	}
	cfg, err := client.LoadConfig(path)
	if err != nil {
		return err
	}
	conn := connection{Server: cfg.Server, KeyPrefix: security.ShownAPIKey(cfg.APIKey), CAFile: cfg.CAFile, AllowHTTP: cfg.AllowHTTP, Config: path}
	if err := conn.check(ctx, b); err != nil {
		return err
	}
	return conn.print(env, "Logged in. --remote uses this site:")
}
