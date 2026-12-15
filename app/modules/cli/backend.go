package cli

import (
	"context"
	"log/slog"

	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
)

// Mode is where a command carries out its operations.
type Mode int

const (
	// ModeLocal works directly on the data directory of this machine.
	ModeLocal Mode = iota
)

// Backend carries out the operations of the commands, so that a command does
// not depend on where its operations run.
type Backend interface {
	// Mode reports which mode the backend works in.
	Mode() Mode
}

// LocalBackend is the Backend working on the local data directory.
type LocalBackend struct{}

// Mode reports ModeLocal.
func (LocalBackend) Mode() Mode { return ModeLocal }

// Backend returns the Backend for this run. Every command runs in the local
// mode.
func (e *Env) Backend() Backend {
	return LocalBackend{}
}

// NotifyServer tells a running server that the database was changed by a
// local command, through POST /reload on the control socket. When a server
// holds the data directory lock but cannot be notified, it warns that the
// server picks up the change on the next request that reads it; the command
// still succeeds.
func (LocalBackend) NotifyServer() {
	client, err := newControlClient(modules.ControlNotifyTimeout)
	notified := false
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), modules.ControlNotifyTimeout)
		defer cancel()
		notified = control.Notify(ctx, client, modules.LockedByAnother)
	} else if locked, lerr := modules.LockedByAnother(); lerr == nil && !locked {
		notified = true
	}
	if !notified {
		slog.Warn("the running server was not notified; it will pick up the change on the next request that reads it")
	}
}
