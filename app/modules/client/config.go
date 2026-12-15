package client

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

// configDirName and configFileName place cli.json under os.UserConfigDir().
const (
	configDirName  = "secure_hands"
	configFileName = "cli.json"
)

// maxConfigBytes caps the size of cli.json that LoadConfig reads.
const maxConfigBytes = 64 << 10

// Config is the connection of the remote mode that "remote login" saves in
// cli.json: the public URL of the site, the API key, the PEM file of extra
// certificate authorities (nil for none) and whether plain HTTP to a host
// that is not a loopback address is accepted.
type Config struct {
	Server    string  `json:"server"`
	APIKey    string  `json:"api_key"`
	CAFile    *string `json:"ca_file"`
	AllowHTTP bool    `json:"allow_http"`
}

// ErrNoConfig reports that cli.json does not exist.
var ErrNoConfig = errors.New("cli.json does not exist")

// ConfigPath returns the path of cli.json: secure_hands/cli.json under the
// configuration directory of the OS user (os.UserConfigDir).
func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", modules.NewExitErrorf(modules.ExitConfig, "cannot find the configuration directory of the user: %v", err)
	}
	return filepath.Join(dir, configDirName, configFileName), nil
}

// LoadConfig reads cli.json at path. A missing file is ErrNoConfig. A file
// that other users can access, that cannot be read or that does not hold a
// valid connection is an ExitError with ExitConfig (ExitFileIO for a read
// error).
func LoadConfig(path string) (*Config, error) {
	if err := security.CheckPrivateFile(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoConfig
		}
		var insecure *security.InsecurePermissionsError
		if errors.As(err, &insecure) {
			return nil, modules.NewExitError(modules.ExitConfig, insecure.Error())
		}
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	invalid := func(reason string) error {
		return modules.NewExitErrorf(modules.ExitConfig, "%s is invalid: %s; run \"%s remote login\" again", path, reason, modules.AppName)
	}
	if len(raw) > maxConfigBytes {
		return nil, invalid("the file is too large")
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, invalid(err.Error())
	}
	if _, err := ParseServerURL(cfg.Server); err != nil {
		return nil, invalid("server: " + err.Error())
	}
	if !security.ValidAPIKey(cfg.APIKey) {
		return nil, invalid("api_key is not an API key")
	}
	if cfg.CAFile != nil && *cfg.CAFile == "" {
		cfg.CAFile = nil
	}
	return &cfg, nil
}

// SaveConfig writes cfg to cli.json at path, readable only by the current
// user: its directory is created private when missing, and the content is
// written to a temporary file in the same directory, synced and renamed over
// path. Failures are ExitErrors with ExitFileIO.
func SaveConfig(path string, cfg *Config) error {
	dir := filepath.Dir(path)
	if err := security.MkdirPrivate(dir); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot create %s: %v", dir, err)
	}
	raw, err := json.Marshal(cfg, json.Deterministic(true))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+configFileName+".*.tmp")
	if err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	// CreateTemp creates the file with mode 0600; Chmod keeps it so under
	// any umask.
	if err := f.Chmod(0o600); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	if err := f.Sync(); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	ok = true
	if err := security.SyncDir(dir); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	return nil
}

// RemoveConfig deletes cli.json at path and reports whether it existed.
func RemoveConfig(path string) (bool, error) {
	err := os.Remove(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, modules.NewExitErrorf(modules.ExitFileIO, "cannot remove %s: %v", path, err)
}

// String renders the connection without the API key: the server and the
// shown part of the key.
func (c *Config) String() string {
	return fmt.Sprintf("%s (%s...)", c.Server, security.ShownAPIKey(c.APIKey))
}
