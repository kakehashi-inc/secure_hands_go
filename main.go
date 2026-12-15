package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	// The embedded IANA time zone database lets every OS, Windows included,
	// load the time zone names that users and settings store.
	_ "time/tzdata"

	"secure_hands/app/modules"
	"secure_hands/app/modules/cli"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
	_ "secure_hands/app/workers" // registers modules.StartServer via init()

	"github.com/alecthomas/kong"
)

// version is injected at release time via -ldflags "-X main.version=...".
var version = "dev"

// CLI is the top-level command structure with the global flags. The commands
// are implemented in app/modules/cli.
type CLI struct {
	DataDir string `help:"Data directory (default: the data directory next to the executable; required with \"go run\")" name:"data-dir" type:"path" placeholder:"DIR"`
	Quiet   bool   `help:"Print only the result" short:"q"`
	JSON    bool   `help:"Print the result, warnings and errors as JSON" name:"json"`

	Setup    cli.SetupCmd    `cmd:"" help:"Set up the data directory, or change its settings while the server is stopped"`
	Service  cli.ServiceCmd  `cmd:"" help:"Run and control the server"`
	Version  cli.VersionCmd  `cmd:"" help:"Show the version"`
	Licenses cli.LicensesCmd `cmd:"" help:"Show the license texts"`
}

// exitRequest is the panic value of the kong exit hook. It carries the exit
// code kong asks for after printing the help.
type exitRequest struct{ code int }

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run parses args, applies the global flags and runs the selected command,
// writing to stdout and stderr, and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	// Wire binary-embedded assets into the modules package.
	modules.MigrationsFS = migrationsFS
	modules.FrontendFS = frontendFS
	modules.LegalFS = legalFS
	modules.AppVersion = version

	var c CLI
	parser, err := newParser(&c, stdout, stderr)
	if err != nil {
		modules.WriteError(stderr, err.Error(), "", modules.OutputText)
		return modules.ExitGeneral
	}
	ctx, exitCode, exited, err := parse(parser, args)
	if exited {
		return exitCode
	}
	if err != nil {
		var parseErr *kong.ParseError
		if errors.As(err, &parseErr) && parseErr.Context != nil {
			_ = parseErr.Context.PrintUsage(false)
			fmt.Fprintln(stdout)
		}
		modules.WriteError(stderr, err.Error(), "", modules.OutputText)
		return modules.ExitUsage
	}
	// Every file and directory the process creates is private to its user.
	security.SetUmask()

	mode := modules.OutputText
	switch {
	case c.Quiet && c.JSON:
		modules.WriteError(stderr, "--quiet and --json cannot be used together", "", modules.OutputText)
		return modules.ExitArgument
	case c.Quiet:
		mode = modules.OutputQuiet
	case c.JSON:
		mode = modules.OutputJSON
	}
	slog.SetDefault(slog.New(modules.NewLogHandler(stdout, stderr, mode)))

	err = modules.SetDataDir(c.DataDir)
	if err == nil {
		err = ctx.Run(cli.NewEnv(mode, stdout, stderr))
	}
	if err != nil {
		if msg := err.Error(); msg != "" {
			modules.WriteError(stderr, msg, modules.ErrorCodeOf(err), mode)
		}
		return modules.ExitCodeOf(err)
	}
	return modules.ExitSuccess
}

// newParser returns the kong parser of the command line that fills c and
// writes the help and usage to stdout and stderr. Its exit hook panics with
// an exitRequest, which parse recovers.
func newParser(c *CLI, stdout, stderr io.Writer) (*kong.Kong, error) {
	return kong.New(c,
		kong.Name(modules.AppName),
		kong.Description(modules.ProductName+": secure file exchange server with an embedded web UI."),
		kong.Writers(stdout, stderr),
		kong.Exit(func(code int) { panic(exitRequest{code: code}) }),
		kong.ConfigureHelp(kong.HelpOptions{Compact: true}),
		// Defaults are referenced from constants so help text never drifts.
		kong.Vars{
			"default_listen": settings.DefaultListenAddress,
			"default_port":   strconv.Itoa(settings.DefaultPort),
		},
	)
}

// parse parses args with parser. When kong ends the run itself (after
// printing the help), exited is true and exitCode is the code kong asked for.
func parse(parser *kong.Kong, args []string) (ctx *kong.Context, exitCode int, exited bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			req, ok := r.(exitRequest)
			if !ok {
				panic(r)
			}
			ctx, exitCode, exited, err = nil, req.code, true, nil
		}
	}()
	ctx, err = parser.Parse(args)
	return ctx, 0, false, err
}
