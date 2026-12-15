package cli

import (
	"context"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// Messages of key rotate.
const (
	keyRotateStoppedMessage = "stop the server before rotating the key"
	keyRotateKeyAdvice      = "Back up the new secret.key now, apart from the database backups."
	keyRotateBackupAdvice   = "A database backup made before this rotation, such as %s, can be restored only with " +
		"the secret.key backed up before it; keep that key file as long as you keep those backups."
	keyRotateResumedAdvice = "A database backup made before this rotation can be restored only with the secret.key " +
		"backed up before it; keep that key file as long as you keep those backups."
)

// KeyCmd groups the commands on secret.key.
type KeyCmd struct {
	Rotate KeyRotateCmd `cmd:"" help:"Add a new key generation to secret.key and encrypt the stored keys and secrets with it (server stopped, local mode only)"`
}

// KeyRotateCmd rotates the keys of secret.key.
type KeyRotateCmd struct {
	localCommand
}

// Run takes the data directory lock (the server must be stopped), opens the
// database and secret.key, and rotates the keys (services.Keys.Rotate),
// printing the progress. An interrupted rotation continues on the next run.
// -q prints the current key generation.
func (c *KeyRotateCmd) Run(env *Env) error {
	if err := modules.CheckLocalDataDir(); err != nil {
		return err
	}
	dir, err := modules.DataDir()
	if err != nil {
		return err
	}
	dbPath, err := modules.ResolveDBPath()
	if err != nil {
		return err
	}
	completed, err := modules.ReadSetupCompleted(context.Background(), dbPath)
	if err != nil {
		return err
	}
	if !completed {
		return modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	if err := modules.Lock(); err != nil {
		if modules.ExitCodeOf(err) == modules.ExitConfig {
			return modules.NewExitError(modules.ExitConfig, keyRotateStoppedMessage)
		}
		return err
	}
	defer func() { _ = modules.Unlock() }()
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	ctx, stop := interruptContext()
	defer stop()
	keys := services.NewKeys(b.users)
	last := time.Now()
	keys.Progress = func(n services.KeyRotationCounts) {
		if now := time.Now(); now.Sub(last) >= progressInterval {
			last = now
			env.Text("  %s", rotationCounts(n))
		}
	}
	env.Text("Rotating the keys of %s...", dir)
	out, err := keys.Rotate(ctx, dir, b.keyring)
	if ctx.Err() != nil {
		return modules.NewExitError(modules.ExitExec, "key rotation interrupted; run key rotate again to finish it")
	}
	if err != nil {
		return err
	}
	if out.Resumed {
		env.Text("Continued the unfinished rotation to key generation %d.", out.Current)
	} else {
		env.Text("Key generation %d is now current.", out.Current)
	}
	env.Text("Encrypted again: %s.", rotationCounts(out.Rewrapped))
	removed := make([]string, len(out.Removed))
	for i, g := range out.Removed {
		removed[i] = strconv.FormatUint(uint64(g), 10)
	}
	env.Text("Removed key generations: %s.", joinOrDash(removed))
	env.Text(keyRotateKeyAdvice)
	if out.Backup != "" {
		env.Text(keyRotateBackupAdvice, out.Backup)
	} else {
		env.Text(keyRotateResumedAdvice)
	}
	env.Quiet(strconv.FormatUint(uint64(out.Current), 10))
	return env.JSON(out)
}

// rotationCounts renders the counts of a key rotation.
func rotationCounts(n services.KeyRotationCounts) string {
	parts := []string{
		strconv.FormatInt(n.Blobs, 10) + " files",
		strconv.FormatInt(n.UploadSessions, 10) + " uploads",
		strconv.FormatInt(n.APIKeys, 10) + " API keys",
		strconv.FormatInt(n.UserSecrets, 10) + " two-factor secrets",
		strconv.FormatInt(n.Settings, 10) + " settings",
		strconv.FormatInt(n.StorageBackends, 10) + " storage secrets",
	}
	return strings.Join(parts, ", ")
}
