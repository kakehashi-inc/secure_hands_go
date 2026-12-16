package cli

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

// notRunningMessage is printed when no server runs on the data directory.
const notRunningMessage = "Server is not running"

// ServiceCmd groups the commands that run and control the server.
type ServiceCmd struct {
	Start     ServiceStartCmd     `cmd:"" help:"Start the server in the foreground"`
	Stop      ServiceStopCmd      `cmd:"" help:"Stop the running server"`
	Status    ServiceStatusCmd    `cmd:"" help:"Show the status of the running server"`
	Reload    ServiceReloadCmd    `cmd:"" help:"Make the running server reload its settings"`
	UnblockIP ServiceUnblockIPCmd `cmd:"" name:"unblock-ip" help:"Clear the failed logins of an IP address in the running server"`
}

// ServiceStartCmd runs the server until SIGINT, SIGTERM or "service stop".
type ServiceStartCmd struct {
	localCommand
	Listen *string `help:"Listen address for this run: an IPv4 or IPv6 address (default: saved setting or ${default_listen})" placeholder:"ADDR"`
	Port   *int    `help:"Listen port for this run (default: saved setting or ${default_port})" placeholder:"N"`
}

// Run validates the flags and starts the server.
func (c *ServiceStartCmd) Run(_ *Env) error {
	var opts modules.ServerOptions
	if c.Listen != nil {
		addr, err := settings.ParseListenAddress(*c.Listen)
		if err != nil {
			return modules.NewExitErrorf(modules.ExitArgument, "invalid --listen %q: %v", *c.Listen, err)
		}
		opts.Listen = addr
	}
	if c.Port != nil {
		p, err := settings.ParsePort(strconv.Itoa(*c.Port))
		if err != nil {
			return modules.NewExitErrorf(modules.ExitArgument, "invalid --port %d: %v", *c.Port, err)
		}
		opts.Port = p
	}
	if modules.StartServer == nil {
		return modules.NewExitError(modules.ExitGeneral, "the server is not linked into this executable")
	}
	return modules.StartServer(opts)
}

// ServiceStopCmd stops the running server and waits until it has released
// the data directory lock.
type ServiceStopCmd struct {
	localCommand
}

// Run sends POST /shutdown and polls the lock every StopPollInterval for up
// to StopWaitTimeout.
func (c *ServiceStopCmd) Run(env *Env) error {
	client, err := controlClient(modules.ControlRequestTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), modules.ControlRequestTimeout)
	defer cancel()
	if err := client.Shutdown(ctx); err != nil {
		running, rerr := serverRunning(err)
		if rerr != nil {
			return rerr
		}
		if !running {
			env.Text(notRunningMessage)
			return env.JSON(map[string]string{"status": "not_running"})
		}
		return controlError(err)
	}
	deadline := time.Now().Add(modules.StopWaitTimeout)
	for {
		locked, err := modules.LockedByAnother()
		if err != nil {
			return modules.NewExitErrorf(modules.ExitFileIO, "cannot check the lock file: %v", err)
		}
		if !locked {
			env.Text("Server stopped")
			return env.JSON(map[string]string{"status": "stopped"})
		}
		if time.Now().After(deadline) {
			return modules.NewExitErrorf(modules.ExitTimeout, "server did not stop within %d seconds",
				int(modules.StopWaitTimeout/time.Second))
		}
		time.Sleep(modules.StopPollInterval)
	}
}

// ServiceStatusCmd shows the status of the running server.
type ServiceStatusCmd struct {
	localCommand
}

// Run prints the status as a table (text), "running" (-q) or the status
// object with times in the OS time zone (--json). When no server runs it
// prints "Server is not running" ("not running" with -q) and exits with
// ExitExec.
func (c *ServiceStatusCmd) Run(env *Env) error {
	client, err := controlClient(modules.ControlRequestTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), modules.ControlRequestTimeout)
	defer cancel()
	st, err := client.Status(ctx)
	if err != nil {
		running, rerr := serverRunning(err)
		if rerr != nil {
			return rerr
		}
		if !running {
			env.Text(notRunningMessage)
			env.Quiet("not running")
			if jerr := env.JSON(map[string]string{"status": "not_running"}); jerr != nil {
				return jerr
			}
			return &modules.ExitError{Code: modules.ExitExec, Message: ""}
		}
		return controlError(err)
	}
	env.Quiet(st.Status)
	env.Table(statusRows(st))
	return env.JSON(localStatus(st))
}

// ServiceReloadCmd makes the running server reload its settings.
type ServiceReloadCmd struct {
	localCommand
}

// Run sends POST /reload and prints what was reloaded and which saved
// settings need a restart. With -q it prints only the keys that need a
// restart, one per line.
func (c *ServiceReloadCmd) Run(env *Env) error {
	client, err := controlClient(modules.ControlRequestTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), modules.ControlRequestTimeout)
	defer cancel()
	res, err := client.Reload(ctx)
	if err != nil {
		running, rerr := serverRunning(err)
		if rerr != nil {
			return rerr
		}
		if !running {
			return modules.NewExitError(modules.ExitExec, notRunningMessage)
		}
		return controlError(err)
	}
	if len(res.Reloaded) == 0 {
		env.Text("Reloaded")
	} else {
		env.Text("Reloaded: %s", strings.Join(res.Reloaded, ", "))
	}
	if len(res.RestartRequired) > 0 {
		env.Text("Restart required for: %s", strings.Join(res.RestartRequired, ", "))
	}
	for _, k := range res.RestartRequired {
		env.Quiet(k)
	}
	return env.JSON(res)
}

// ServiceUnblockIPCmd clears the failed logins of an IP address.
type ServiceUnblockIPCmd struct {
	localCommand
	Address string `arg:"" placeholder:"ADDRESS" help:"IPv4 or IPv6 address; an IPv6 address stands for its /64 network"`
}

// Run asks the running server to clear the records of the address (POST
// /unblock on the control socket).
func (c *ServiceUnblockIPCmd) Run(env *Env) error {
	addr, err := netip.ParseAddr(strings.TrimSpace(c.Address))
	if err != nil || addr.Zone() != "" {
		return argumentErrorf("invalid ADDRESS %q: give one IPv4 or IPv6 address", c.Address)
	}
	ip := addr.Unmap().String()
	return clearFailedLogins(env, control.UnblockIP, ip, "address", "from "+ip)
}

// clearFailedLogins sends POST /unblock {kind, value} to the running server
// and prints how many records it cleared; key names the value in the JSON
// result and what describes it in the text. The records live in the memory
// of the server, so nothing is done when it is not running.
func clearFailedLogins(env *Env, kind, value, key, what string) error {
	cl, err := controlClient(modules.ControlRequestTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), modules.ControlRequestTimeout)
	defer cancel()
	n, err := cl.Unblock(ctx, kind, value)
	if err != nil {
		running, rerr := serverRunning(err)
		if rerr != nil {
			return rerr
		}
		if !running {
			env.Text("%s; the failed logins and password reset requests are kept in its memory only, so nothing is blocked.", notRunningMessage)
			env.Quiet("not running")
			return env.JSON(map[string]string{"status": "not_running"})
		}
		return controlError(err)
	}
	env.Text("Cleared %d records of failed logins and password reset requests %s.", n, what)
	env.Quiet(strconv.Itoa(n))
	return env.JSON(map[string]any{key: value, "cleared": n})
}

// controlClient checks that the data directory is set up and private, and
// returns the client of newControlClient.
func controlClient(timeout time.Duration) (*control.Client, error) {
	if err := modules.CheckLocalDataDir(); err != nil {
		return nil, err
	}
	return newControlClient(timeout)
}

// newControlClient returns a client for the control socket of the data
// directory that authenticates with the control token derived from
// secret.key and bounds each request by timeout. A socket path that is too
// long and an unusable secret.key are ExitErrors.
func newControlClient(timeout time.Duration) (*control.Client, error) {
	dir, err := modules.DataDir()
	if err != nil {
		return nil, err
	}
	sock := control.SocketPath(dir)
	if err := control.CheckSocketPath(sock); err != nil {
		return nil, err
	}
	keyring, err := encryption.Load(dir)
	if err != nil {
		return nil, err
	}
	token, err := control.Token(keyring)
	if err != nil {
		return nil, err
	}
	return control.NewClient(sock, token, timeout), nil
}

// serverRunning decides, after a control request failed with err, whether a
// server runs. A server runs when another process holds the data directory
// lock; it is reported as not running only when the socket was unreachable
// and nobody holds the lock.
func serverRunning(err error) (bool, error) {
	if !errors.Is(err, control.ErrUnreachable) {
		return true, nil
	}
	locked, lerr := modules.LockedByAnother()
	if lerr != nil {
		return false, modules.NewExitErrorf(modules.ExitFileIO, "cannot check the lock file: %v", lerr)
	}
	return locked, nil
}

// controlError converts a failed control request of a running server into
// an ExitError: 401 is ExitAuth, a timeout is ExitTimeout, and anything else
// (including a server that holds the lock but whose socket is unreachable,
// e.g. while it starts) is ExitExec.
func controlError(err error) error {
	var se *control.StatusError
	switch {
	case errors.As(err, &se) && se.StatusCode == 401:
		return modules.NewExitError(modules.ExitAuth,
			"the control socket rejected the token: secret.key does not match the running server")
	case errors.Is(err, control.ErrTimeout):
		return modules.NewExitErrorf(modules.ExitTimeout, "the server did not answer in time: %v", err)
	case errors.Is(err, control.ErrUnreachable):
		return modules.NewExitErrorf(modules.ExitExec,
			"the data directory is locked by another %s process, but its control socket is unreachable: %v",
			modules.AppName, err)
	default:
		return modules.NewExitError(modules.ExitExec, err.Error())
	}
}

// statusRows returns the rows of the status table, times in the OS time zone.
func statusRows(st *control.Status) [][]string {
	optTime := func(t *i18n.UTCTime) string {
		if t == nil {
			return "-"
		}
		return i18n.FormatTableTime(t.Time(), time.Local)
	}
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	mail := "not configured"
	if st.Mail.Configured {
		mail = fmt.Sprintf("sent %d, failed %d", st.Mail.Sent, st.Mail.Failed)
		if st.Mail.LastFailureAt != nil {
			stage := ""
			if st.Mail.LastFailureStage != nil {
				stage = " at " + *st.Mail.LastFailureStage
			}
			mail += fmt.Sprintf(", last failure %s%s", optTime(st.Mail.LastFailureAt), stage)
		}
	}
	logRow := func(name string, l control.LogFileStatus) []string {
		v := fmt.Sprintf("dropped %d", l.Dropped)
		if l.LastFailureAt != nil {
			v += ", last failure " + optTime(l.LastFailureAt)
		}
		return []string{"log " + name, v}
	}
	publicURL := st.PublicURL
	if publicURL == "" {
		publicURL = "-"
	}
	return [][]string{
		{"KEY", "VALUE"},
		{"status", st.Status},
		{"version", st.Version},
		{"pid", strconv.Itoa(st.PID)},
		{"started at", optTime(&st.StartedAt)},
		{"uptime", formatUptime(st.UptimeSeconds)},
		{"listen", st.Listen},
		{"public url", publicURL},
		{"tls", yesNo(st.TLS)},
		{"data dir", st.DataDir},
		{"schema version", strconv.FormatInt(st.SchemaVersion, 10)},
		{"sse connections", strconv.Itoa(st.SSEConnections)},
		{"active transfers", strconv.Itoa(st.ActiveTransfers)},
		{"goroutines", strconv.Itoa(st.Goroutines)},
		{"memory total", formatBytes(st.MemoryTotalBytes)},
		{"memory heap objects", formatBytes(st.MemoryHeapObjectsBytes)},
		{"next timer", optTime(st.NextTimerAt)},
		{"mail", mail},
		logRow("app", st.LogFiles.App),
		logRow("error", st.LogFiles.Error),
		logRow("auth", st.LogFiles.Auth),
		logRow("access", st.LogFiles.Access),
		logRow("audit", st.LogFiles.Audit),
	}
}

// formatUptime renders seconds as "1d 2h 3m 4s", leaving out leading zero
// units.
func formatUptime(sec int64) string {
	d, h, m, s := sec/86400, sec/3600%24, sec/60%60, sec%60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm %ds", d, h, m, s)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// formatBytes renders n with a binary unit (B, KiB, MiB, GiB, TiB) and one
// decimal.
func formatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, u := range []string{"KiB", "MiB", "GiB", "TiB"} {
		v /= unit
		if v < unit || u == "TiB" {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%d B", n)
}

// localStatus returns the JSON form of st for --json: the same members as
// GET /status, with times in the OS time zone as RFC 3339.
func localStatus(st *control.Status) map[string]any {
	optTime := func(t *i18n.UTCTime) any {
		if t == nil {
			return nil
		}
		return i18n.FormatRFC3339(t.Time(), time.Local)
	}
	logFile := func(l control.LogFileStatus) map[string]any {
		return map[string]any{"dropped": l.Dropped, "last_failure_at": optTime(l.LastFailureAt)}
	}
	return map[string]any{
		"status":                    st.Status,
		"version":                   st.Version,
		"pid":                       st.PID,
		"started_at":                optTime(&st.StartedAt),
		"uptime_seconds":            st.UptimeSeconds,
		"listen":                    st.Listen,
		"public_url":                st.PublicURL,
		"tls":                       st.TLS,
		"data_dir":                  st.DataDir,
		"schema_version":            st.SchemaVersion,
		"sse_connections":           st.SSEConnections,
		"active_transfers":          st.ActiveTransfers,
		"goroutines":                st.Goroutines,
		"memory_total_bytes":        st.MemoryTotalBytes,
		"memory_heap_objects_bytes": st.MemoryHeapObjectsBytes,
		"next_timer_at":             optTime(st.NextTimerAt),
		"mail": map[string]any{
			"configured":         st.Mail.Configured,
			"sent":               st.Mail.Sent,
			"failed":             st.Mail.Failed,
			"last_failure_at":    optTime(st.Mail.LastFailureAt),
			"last_failure_stage": st.Mail.LastFailureStage,
		},
		"log_files": map[string]any{
			"app":    logFile(st.LogFiles.App),
			"error":  logFile(st.LogFiles.Error),
			"auth":   logFile(st.LogFiles.Auth),
			"access": logFile(st.LogFiles.Access),
			"audit":  logFile(st.LogFiles.Audit),
		},
	}
}
