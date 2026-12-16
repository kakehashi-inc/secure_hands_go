package cli

import (
	"strconv"

	"secure_hands/app/modules/settings"
)

// Commands is the command tree of the CLI, in the order of the help.
type Commands struct {
	Setup         SetupCmd         `cmd:"" help:"Set up the data directory, or change its settings while the server is stopped (local mode only)"`
	Service       ServiceCmd       `cmd:"" help:"Run and control the server (local mode only)"`
	Remote        RemoteCmd        `cmd:"" help:"Save, remove or check the site and the API key of the remote mode"`
	PasswordReset PasswordResetCmd `cmd:"" name:"password-reset" help:"Reset a forgotten password by email (no API key or setup needed)"`
	System        SystemCmd        `cmd:"" help:"Show the version, the API description and the time zones of the server"`
	Settings      SettingsCmd      `cmd:"" help:"Show and change the settings of the site, send a test mail and set the logo"`
	Stats         StatsCmd         `cmd:"" help:"Show the status of the server and the statistics of the transfers"`
	Log           LogCmd           `cmd:"" help:"List, export and delete the audit log and the access log, and answer the requests of people about their records"`
	User          UserCmd          `cmd:"" help:"Manage the users"`
	Group         GroupCmd         `cmd:"" help:"Manage the groups"`
	APIKey        APIKeyCmd        `cmd:"" name:"apikey" help:"Manage the API keys"`
	File          FileCmd          `cmd:"" help:"Send, list, change, share and download files"`
	Request       RequestCmd       `cmd:"" help:"Manage the file request links and the files received through them"`
	Upload        UploadCmd        `cmd:"" help:"List and cancel your unfinished uploads (remote mode only)"`
	Me            MeCmd            `cmd:"" help:"Manage your own account (remote mode only)"`
	Compat        CompatCmd        `cmd:"" help:"Switch and list the forwarding of imported links"`
	Storage       StorageCmd       `cmd:"" help:"Manage the storages of the files"`
	Key           KeyCmd           `cmd:"" help:"Rotate the keys of secret.key (local mode only)"`
	Maintenance   MaintenanceCmd   `cmd:"" help:"Check the data directory and back up the database (local mode only)"`
	Version       VersionCmd       `cmd:"" help:"Show the version of this executable (system info shows the version of the server)"`
	Licenses      LicensesCmd      `cmd:"" help:"Show the license texts"`
}

// HelpVars are the values that the help texts of Commands interpolate
// (kong variables); defaults come from the constants so that the help never
// drifts.
var HelpVars = map[string]string{
	"default_listen": settings.DefaultListenAddress,
	"default_port":   strconv.Itoa(settings.DefaultPort),
}
