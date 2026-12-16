package workers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

func init() {
	// Register the server entry point so the CLI (modules) can start it.
	modules.StartServer = startServer
}

// reloader is one part of the server state that POST /reload reads again.
type reloader struct {
	name string
	fn   func() error
}

// core holds the state shared by the public HTTP server and the control
// server.
type core struct {
	db            *sql.DB
	startTime     time.Time
	dataDir       string
	listen        string // host:port of the public listener
	schemaVersion int64
	controlToken  string

	// site holds what the public URL saved at start decides for the run.
	site site
	// crossOrigin rejects cross-origin requests that change state; it trusts
	// the origin of the public URL.
	crossOrigin *http.CrossOriginProtection
	// index is the index.html template of the SPA build.
	index *template.Template
	// static holds the other files of the SPA build and legal the license
	// texts, by URL path without the leading "/".
	static map[string]*staticFile
	legal  map[string]*staticFile
	// openAPI is the API description; nil when the binary has none.
	openAPI *staticFile
	// cert is the TLS certificate of the public listener; nil when the
	// listener speaks plain HTTP.
	cert *certificate

	// settings holds the current settings snapshot. The server.* values of
	// the running server are the ones read at start, whatever later
	// snapshots hold.
	settings *settings.Store
	// startSettings holds the saved server.* settings read at start; reload
	// compares the saved values against them to report restart_required.
	startSettings map[string]string
	// reloaders run in order on POST /reload.
	reloaders []reloader
	// unblock clears the rate-limit records matching kind and value and
	// returns how many it cleared; nil while no rate limiter keeps records.
	unblock func(kind, value string) int
	// keyring is the secret.key read at start.
	keyring *encryption.Keyring
	// clientIPs finds the client IP of requests through the trusted proxies
	// read at start.
	clientIPs *security.ClientIPResolver
	// authLog, limits, sessions and reauth are the authentication of the
	// public listener, auth the login, totp the two-factor authentication,
	// users the account operations and groups the group operations
	// (initAuth).
	authLog  *services.AuthLog
	limits   *services.AuthLimits
	sessions *services.Sessions
	reauth   *services.Reauthenticator
	auth     *services.Auth
	totp     *services.TOTP
	users    *services.Users
	groups   *services.Groups
	// apiKeys authenticates API keys; while it is nil every key is
	// unauthenticated (reason invalid). keys runs the API key operations
	// and events delivers the change notifications to the event streams.
	apiKeys apiKeyAuth
	keys    *services.APIKeys
	events  *services.Events
	// store keeps the files, files runs the file operations and storages
	// manages the storage backends (initAuth).
	store    *storage.Local
	files    *services.Files
	storages *services.Storage
	// admin runs the settings and the logo, logs the log operations and
	// statusPage the status page and the statistics (initAuth).
	admin *services.Settings
	// mailer sends the mails and resets runs the password resets
	// (initAuth).
	mailer     *services.Mailer
	resets     *services.PasswordResets
	logs       *services.Logs
	statusPage *services.StatusPage
	// stoppers run in order on stop, after the public server has stopped and
	// before the database is closed.
	stoppers []func()
	// logFiles are the log files of the data directory; expiry is the expiry
	// timer. Both are nil until the server has opened them.
	logFiles *modules.LogFiles
	expiry   *services.Expiry

	httpSrv    *http.Server
	controlSrv *http.Server
	stopping   chan struct{}
	stopOnce   sync.Once
}

// startServer runs the server for the data directory until it is stopped by
// SIGINT, SIGTERM or POST /shutdown on the control socket. The order of the
// start-up steps is fixed: data directory permissions and database file,
// control socket path length and the data directory lock; then, with the log
// files open, the warning about running as root, the steps of runServer, and
// the stop. An error that ends the run after the log files are open is also
// written to the error file. The log files are closed and the lock is
// released at the end.
func startServer(opts modules.ServerOptions) error {
	dataDir, err := modules.DataDir()
	if err != nil {
		return err
	}
	if err := modules.CheckDataDir(); err != nil {
		return err
	}
	if err := modules.RequireSetUp(); err != nil {
		return err
	}
	sockPath := control.SocketPath(dataDir)
	if err := control.CheckSocketPath(sockPath); err != nil {
		return err
	}
	if err := modules.Lock(); err != nil {
		return err
	}
	defer func() { _ = modules.Unlock() }()

	// From here on the app and error records also go to the log files.
	prevLogger := slog.Default()
	logFiles := modules.OpenLogFiles(dataDir, prevLogger.Handler(), modules.LogKinds...)
	slog.SetDefault(slog.New(modules.NewFileLogHandler(prevLogger.Handler(), logFiles)))
	defer func() {
		slog.SetDefault(prevLogger)
		logFiles.Close()
	}()
	modules.WarnRunningAsRoot()
	err = runServer(opts, dataDir, sockPath, logFiles)
	logFailure(logFiles, err)
	return err
}

// logFailure writes err, the error that ends the run, to the error file
// only, as an ERROR line; the command prints it to the standard error. Nil
// and empty errors are not written.
func logFailure(files *modules.LogFiles, err error) {
	if err == nil || err.Error() == "" {
		return
	}
	slog.New(modules.NewFileLogHandler(slog.DiscardHandler, files)).Error(err.Error())
}

// runServer starts and runs the server once the data directory lock is held
// and the log files are open. The order of the steps is fixed: the setup
// state, read without applying migrations; secret.key (presence, permissions
// and format), so that a missing or wrong key file stops the start before
// the database is migrated or backed up; the database, its migrations and
// PRAGMA optimize; the match of secret.key with the database and the control
// token; the settings and the authentication of the public listener; the
// count of active administrators (a warning
// follows the other start-up warnings when there is none); the web
// interface of the public URL and the TLS certificate; a stale control
// socket; the control listener; then the expiry timer and the public
// listener.
func runServer(opts modules.ServerOptions, dataDir, sockPath string, logFiles *modules.LogFiles) error {
	ctx := context.Background()
	dbPath, err := modules.ResolveDBPath()
	if err != nil {
		return err
	}
	completed, err := modules.ReadSetupCompleted(ctx, dbPath)
	if err != nil {
		return err
	}
	if !completed {
		return modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	keyring, err := encryption.Load(dataDir)
	if err != nil {
		return err
	}
	db, err := modules.OpenDB(dbPath)
	if err != nil {
		return err
	}
	// The database is closed by stop on a normal shutdown; this covers the
	// failures before the servers run. Closing twice is harmless.
	defer db.Close()
	modules.OptimizeDB(db)
	if err := encryption.VerifyDatabase(ctx, db, keyring); err != nil {
		return err
	}
	if len(keyring.Generations()) > 1 {
		slog.Warn("key rotation is not finished; run key rotate again")
	}
	token, err := control.Token(keyring)
	if err != nil {
		return err
	}
	schemaVersion, err := modules.SchemaVersion(db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read the schema version: %v", err)
	}
	snap, err := loadStartSettings(db)
	if err != nil {
		return err
	}
	hasAdmin, err := hasActiveAdmin(db)
	if err != nil {
		return err
	}
	host, port := resolveListen(snap, opts)
	startSettings, err := serverSettings(db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	c := &core{
		db:            db,
		startTime:     time.Now(),
		dataDir:       dataDir,
		listen:        net.JoinHostPort(host, strconv.Itoa(port)),
		schemaVersion: schemaVersion,
		controlToken:  token,
		settings:      settings.NewStore(db, snap),
		startSettings: startSettings,
		stopping:      make(chan struct{}),
		logFiles:      logFiles,
		keyring:       keyring,
	}
	if err := c.initAuth(keyring, snap, logFiles); err != nil {
		return err
	}
	defer c.store.Close()
	c.expiry = services.NewExpiry(db, c.settings.Snapshot, logFiles, c.files)
	logFiles.SetOnChange(c.expiry.Recompute)
	c.sessions.Kick, c.sessions.Recompute = c.expiry.Kick, c.expiry.Recompute
	c.keys.Kick, c.keys.Recompute = c.expiry.Kick, c.expiry.Recompute
	c.files.Kick, c.files.Recompute = c.expiry.Kick, c.expiry.Recompute
	c.users.VerificationsChanged = c.expiry.Recompute
	if err := c.initWeb(modules.FrontendFS, modules.LegalFS, modules.APIFS, snap.String(settings.ServerPublicURL)); err != nil {
		return err
	}
	if c.cert, err = startCertificate(snap); err != nil {
		return err
	}

	if err := control.RemoveStale(sockPath); err != nil {
		return err
	}
	controlLn, err := control.Listen(sockPath)
	if err != nil {
		return err
	}
	httpLn, err := net.Listen("tcp", c.listen)
	if err != nil {
		_ = controlLn.Close()
		return modules.NewExitErrorf(modules.ExitExec, "failed to listen on %s: %v", c.listen, err)
	}

	c.reloaders = append(c.reloaders, reloader{name: "settings", fn: c.reloadSettings})
	if c.cert != nil {
		c.reloaders = append(c.reloaders, reloader{name: "tls", fn: c.cert.reload})
	}
	c.reloaders = append(c.reloaders, reloader{name: "timer", fn: func() error {
		c.logFiles.Rescan()
		c.expiry.Recompute()
		return nil
	}}, reloader{name: "events", fn: c.reloadEvents})
	c.stoppers = append(c.stoppers, c.expiry.Stop, c.files.SaveUsage, c.files.Backends().Close)
	// net/http's internal errors (TLS handshake failures, accept failures,
	// ...) are logged as Error lines.
	errLog := slog.NewLogLogger(slog.Default().Handler(), slog.LevelError)
	c.httpSrv = c.newPublicServer(errLog)
	c.controlSrv = &http.Server{
		Handler:           c.controlHandler(),
		ReadHeaderTimeout: modules.ControlReadHeaderTimeout,
		ErrorLog:          errLog,
	}

	snap.LogProblems(true)
	if publicURL := snap.String(settings.ServerPublicURL); !settings.IsSecurePublicURL(publicURL) {
		slog.Warn(settings.NotHTTPSWarning, "url", publicURL)
	}
	if !hasAdmin {
		slog.Warn(modules.NoAdminWarning)
	}
	// Reading and compressing the embedded files leaves megabytes of garbage.
	// Collecting it and returning the memory to the OS here keeps the runtime
	// from releasing it bit by bit while the server is idle.
	debug.FreeOSMemory()
	slog.Info(listenMessage(host, port))
	if err := c.files.Startup(ctx); err != nil {
		slog.Warn("failed to prepare the storage of the files", "error", err)
	}
	c.expiry.Start()
	return c.run(httpLn, controlLn)
}

// reloadEvents tells every event stream that anything may have changed
// (resync), as after a change that the CLI in local mode made, and reads the
// access of the connected users again.
func (c *core) reloadEvents() error {
	c.events.Publish(context.Background(), services.Event{Kind: services.EventResync})
	return nil
}

// newPublicServer returns the http.Server of the public listener: HTTP/1.1
// only for plain HTTP, and HTTP/1.1 and HTTP/2 over TLS when c.cert is set.
// The deadlines of each request are set by the handler; OPTIONS * is passed
// to the handler as well. The event streams end when the server starts to
// shut down.
func (c *core) newPublicServer(errLog *log.Logger) *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	srv := &http.Server{
		Handler:                      c.webHandler(),
		ReadHeaderTimeout:            modules.ReadHeaderTimeout,
		IdleTimeout:                  modules.IdleTimeout,
		MaxHeaderBytes:               modules.MaxHeaderBytes,
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     errLog,
		Protocols:                    protocols,
	}
	if c.cert != nil {
		protocols.SetHTTP2(true)
		srv.TLSConfig = c.cert.tlsConfig()
	}
	if c.events != nil {
		srv.RegisterOnShutdown(c.events.Close)
	}
	return srv
}

// loadStartSettings reads the settings snapshot that the server starts with.
// An invalid saved server.* value is an ExitError with ExitConfig, and so is
// a missing public URL, which means that setup has not completed.
func loadStartSettings(db *sql.DB) (*settings.Snapshot, error) {
	snap, err := settings.Load(context.Background(), db)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	if err := snap.ServerProblem(); err != nil {
		return nil, modules.NewExitError(modules.ExitConfig, err.Error())
	}
	if snap.String(settings.ServerPublicURL) == "" {
		return nil, modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	return snap, nil
}

// hasActiveAdmin reports whether an administrator is active. A failure to
// count them is an ExitError with ExitConfig.
func hasActiveAdmin(db *sql.DB) (bool, error) {
	n, err := models.CountActiveAdmins(context.Background(), db)
	if err != nil {
		return false, modules.NewExitErrorf(modules.ExitConfig, "failed to count the administrators: %v", err)
	}
	return n > 0, nil
}

// reloadSettings reads the settings again (POST /reload).
func (c *core) reloadSettings() error {
	return c.settings.Reload(context.Background())
}

// run serves both listeners until a signal, a shutdown request or a serve
// failure, then stops the servers.
func (c *core) run(httpLn, controlLn net.Listener) error {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	errCh := make(chan error, 2)
	serve := func(name string, fn func() error) {
		if err := fn(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("%s server error: %w", name, err)
		}
	}
	go serve("http", func() error {
		if c.cert != nil {
			// The certificate comes from TLSConfig.GetCertificate.
			return c.httpSrv.ServeTLS(httpLn, "", "")
		}
		return c.httpSrv.Serve(httpLn)
	})
	go serve("control", func() error { return c.controlSrv.Serve(controlLn) })

	var runErr error
	select {
	case <-sigCh:
	case <-c.stopping:
	case runErr = <-errCh:
	}
	slog.Info("shutting down")
	c.stop()
	if runErr != nil {
		return modules.NewExitError(modules.ExitExec, runErr.Error())
	}
	return nil
}

// requestStop starts the shutdown; it is safe to call more than once.
func (c *core) requestStop() {
	c.stopOnce.Do(func() { close(c.stopping) })
}

// stop shuts the server down in order: it stops accepting connections on
// the public listener, waits up to ShutdownGraceTimeout for the requests in
// flight and closes the rest, runs the stoppers, optimizes and closes the
// database, and finally stops the control server, which removes the control
// socket.
func (c *core) stop() {
	ctx, cancel := context.WithTimeout(context.Background(), modules.ShutdownGraceTimeout)
	defer cancel()
	if err := c.httpSrv.Shutdown(ctx); err != nil {
		_ = c.httpSrv.Close()
	}
	for _, fn := range c.stoppers {
		fn()
	}
	modules.OptimizeDB(c.db)
	if err := c.db.Close(); err != nil {
		slog.Warn("failed to close the database", "error", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), modules.ControlShutdownTimeout)
	defer cancel2()
	if err := c.controlSrv.Shutdown(ctx2); err != nil {
		_ = c.controlSrv.Close()
	}
}

// listenMessage returns the log line announcing the public listener.
func listenMessage(host string, port int) string {
	msg := "listening on " + net.JoinHostPort(host, strconv.Itoa(port))
	if host == "0.0.0.0" || host == "::" {
		msg += " (all IPv4 and IPv6 addresses)"
	}
	return msg
}

// resolveListen returns the listen address and port for this run: the flag,
// else the saved setting, else the code default (the snapshot holds the
// default when nothing valid is saved).
func resolveListen(snap *settings.Snapshot, opts modules.ServerOptions) (string, int) {
	host := opts.Listen
	if host == "" {
		host = snap.String(settings.ServerListenAddress)
	}
	port := opts.Port
	if port == 0 {
		port = int(snap.Int(settings.ServerPort))
	}
	return host, port
}

// serverSettings returns the saved settings whose keys start with "server.".
func serverSettings(db *sql.DB) (map[string]string, error) {
	all, err := models.ListSettings(context.Background(), db)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, s := range all {
		if strings.HasPrefix(s.Key, settings.ServerPrefix) {
			out[s.Key] = s.Value
		}
	}
	return out, nil
}

// changedKeys returns, sorted, the keys whose values differ between a and b,
// including keys present in only one of them.
func changedKeys(a, b map[string]string) []string {
	keys := []string{}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			keys = append(keys, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// writeJSON writes v as a JSON response with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes the JSON error body {"error":{"code","message","params"}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, control.ErrorBody{Error: control.ErrorDetail{Code: code, Message: message, Params: map[string]any{}}})
}

// handleHealthz answers 200 {"status":"ok"} when the database answers a ping
// within HealthPingTimeout, and 503 {"status":"unavailable"} otherwise.
func (c *core) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), modules.HealthPingTimeout)
	defer cancel()
	if err := c.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
