package modules

import "time"

// --- Application ---

const (
	// AppName is the identifier of the application: the executable name, the
	// CLI name and the prefix of its files.
	AppName = "secure_hands"
	// ProductName is the name of the product shown to people.
	ProductName = "SecureHands"
)

// --- Administrators ---

const (
	// CreateAdminCommand is the command that creates an administrator.
	CreateAdminCommand = AppName + " user create <email> --role admin --generate-password"
	// NoAdminWarning is the warning about a server without an active
	// administrator, with the command that creates one.
	NoAdminWarning = "no active administrator; create one with: " + CreateAdminCommand
)

// --- Data directory ---

const (
	// DataDirName is the name of the default data directory, created next to
	// the executable.
	DataDirName = "data"
	// DBFileName is the SQLite database file inside the data directory.
	DBFileName = "secure_hands.db"
	// LockFileName is the lock file inside the data directory. The process
	// holding an exclusive lock on it is the only one allowed to run the
	// server, setup or other exclusive maintenance.
	LockFileName = "secure_hands.lock"
	// ControlSocketName is the AF_UNIX socket of the control channel inside
	// the data directory.
	ControlSocketName = "control.sock"
	// SecretKeyFileName is the key file inside the data directory.
	SecretKeyFileName = "secret.key"
	// BackupsDirName is the directory of the database backups inside the
	// data directory.
	BackupsDirName = "backups"
	// LogsDirName is the directory of the log files inside the data
	// directory, with one subdirectory per kind of log file.
	LogsDirName = "logs"
)

// --- Log files ---

const (
	// LogFileWarnInterval is the shortest interval between two warnings of
	// the same kind about the same kind of log file.
	LogFileWarnInterval = 10 * time.Minute
	// LogFileRetryDelay is how long a kind of log file is not opened again
	// after a failure to open or write it, and how long a failed rename of
	// auth.log waits before the next attempt.
	LogFileRetryDelay = 60 * time.Second
)

// --- Database ---

const (
	// BackupGenerations is how many automatic backups of each kind are kept.
	BackupGenerations = 3
	// BackupNameRetries bounds how many times a backup takes a new time stamp
	// when a file of the same name exists.
	BackupNameRetries = 5
)

// --- Server defaults ---

const (
	// ReadHeaderTimeout bounds how long a client may take to send its request
	// headers (protects the server from slowloris-style connections).
	ReadHeaderTimeout = 10 * time.Second
	// IdleTimeout bounds how long an idle keep-alive connection stays open.
	IdleTimeout = 120 * time.Second
	// MaxHeaderBytes caps the size of the request line and headers.
	MaxHeaderBytes = 64 << 10
	// ShutdownGraceTimeout bounds how long a graceful shutdown waits for
	// in-flight requests before the remaining connections are closed.
	ShutdownGraceTimeout = 30 * time.Second
	// HealthPingTimeout bounds the database ping of the health check.
	HealthPingTimeout = 2 * time.Second
)

// --- Control channel ---

const (
	// ControlReadHeaderTimeout bounds how long a control client may take to
	// send its request headers.
	ControlReadHeaderTimeout = 5 * time.Second
	// ControlShutdownTimeout bounds how long the control server waits for the
	// last responses to be sent when the server stops.
	ControlShutdownTimeout = 5 * time.Second
	// ControlRequestTimeout bounds one request of the service commands.
	ControlRequestTimeout = 10 * time.Second
	// ControlNotifyTimeout bounds the reload notification that local commands
	// send after writing to the database.
	ControlNotifyTimeout = 2 * time.Second
	// StopWaitTimeout and StopPollInterval control how long and how often
	// "service stop" checks that the server released the lock.
	StopWaitTimeout  = 40 * time.Second
	StopPollInterval = 200 * time.Millisecond
	// ControlSocketMaxPathBytes is the longest control socket path (in UTF-8
	// bytes) that every supported OS accepts for an AF_UNIX address.
	ControlSocketMaxPathBytes = 103
	// ControlMaxBodyBytes caps the request body of the control channel.
	ControlMaxBodyBytes = 64 << 10
)
