package cli

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// Values of e2e_status of the members of a group key.
const (
	e2eStatusReady    = "ready"
	e2eStatusAwaiting = "awaiting_share"
)

// MeE2ECmd groups the commands on the end-to-end key of the account.
type MeE2ECmd struct {
	Status            MeE2EStatusCmd            `cmd:"" help:"Show your end-to-end key"`
	Init              MeE2EInitCmd              `cmd:"" help:"Create your end-to-end key; the recovery key is shown only once"`
	ChangePassphrase  MeE2EChangePassphraseCmd  `cmd:"" name:"change-passphrase" help:"Change the passphrase of your end-to-end key"`
	RotateRecoveryKey MeE2ERotateRecoveryKeyCmd `cmd:"" name:"rotate-recovery-key" help:"Issue a new recovery key; the earlier one stops working"`
	Reset             MeE2EResetCmd             `cmd:"" help:"Revoke your end-to-end key; what only it could open is lost"`
}

// e2eKeyPairs returns the rows of the end-to-end key k.
func e2eKeyPairs(k services.UserE2EKey, loc *time.Location) [][2]string {
	return [][2]string{
		{"Key ID", idText(k.UserKeyID)},
		{"Fingerprint", k.Fingerprint},
		{"Version", strconv.FormatInt(k.Version, 10)},
		{"Created", tableTime(&k.CreatedAt, loc)},
		{"Updated", tableTime(&k.UpdatedAt, loc)},
	}
}

// MeE2EStatusCmd shows the end-to-end key.
type MeE2EStatusCmd struct {
	remoteCommand
}

// Run prints the active end-to-end key, or that there is none (-q: none,
// --json: null).
func (c *MeE2EStatusCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	k, err := b.GetMyE2EKey(ctx)
	if err != nil {
		return err
	}
	if k == nil {
		env.Text("You have no end-to-end key. Create one with \"me e2e init\".")
		env.Quiet("none")
		return env.JSON(nil)
	}
	return printItem(ctx, env, *k, k.Fingerprint, func(loc *time.Location) [][2]string { return e2eKeyPairs(*k, loc) })
}

// recoveryKeyResult is the result of a command that issues a recovery key.
type recoveryKeyResult struct {
	services.UserE2EKey
	RecoveryKey *string `json:"recovery_key"`
}

// recoveryKeyFile is the private file of --recovery-key-out being
// written: it replaces its path only once the recovery key is registered.
type recoveryKeyFile struct {
	out *outputFile
}

// newRecoveryKeyFile writes the recovery key to a private temporary file
// next to path; a nil path gives a file that does nothing.
func newRecoveryKeyFile(path *string, recovery string) (*recoveryKeyFile, error) {
	if path == nil {
		return &recoveryKeyFile{}, nil
	}
	out, err := createOutput(*path, true)
	if err != nil {
		return nil, err
	}
	if _, err := out.WriteString(encryption.DisplayRecoveryKey(recovery) + "\n"); err != nil {
		out.discard()
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", *path, err)
	}
	return &recoveryKeyFile{out: out}, nil
}

// discard removes the temporary file.
func (f *recoveryKeyFile) discard() {
	if f.out != nil {
		f.out.discard()
	}
}

// printRecoveryKey prints the end-to-end key k with its new recovery key:
// moved into the file of saved when it has one, else on stdout once (-q:
// the key only, --json: recovery_key).
func printRecoveryKey(ctx context.Context, env *Env, k services.UserE2EKey, recovery string, saved *recoveryKeyFile, done string) error {
	res := recoveryKeyResult{UserE2EKey: k}
	if saved.out != nil {
		if err := saved.out.commit(); err != nil {
			return modules.NewExitErrorf(modules.ExitFileIO, "%s, but the recovery key cannot be written: %v; issue a new one with \"me e2e rotate-recovery-key\"",
				done, client.ExitErrorOf(err))
		}
		env.Text("%s (fingerprint %s). The recovery key was written to %s.", done, k.Fingerprint, saved.out.path)
		env.Quiet(saved.out.path)
	} else {
		shown := encryption.DisplayRecoveryKey(recovery)
		res.RecoveryKey = &shown
		env.Text("%s (fingerprint %s).", done, k.Fingerprint)
		env.Text("Recovery key (shown only once; store it where only you can reach it):")
		env.Text("  %s", shown)
		env.Quiet(shown)
	}
	if env.Mode != modules.OutputJSON {
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	return env.JSONAt(res, loc)
}

// MeE2EInitCmd creates the end-to-end key.
type MeE2EInitCmd struct {
	remoteCommand
	PassphraseFile *string `name:"passphrase-file" placeholder:"FILE|-" help:"File with the new passphrase on its first line (default: ask twice on the terminal)"`
	RecoveryKeyOut *string `name:"recovery-key-out" placeholder:"PATH" help:"Write the recovery key to this file (readable by you only) instead of the standard output"`
}

func (c *MeE2EInitCmd) stdinArgs() []*string {
	return []*string{c.PassphraseFile}
}

// Run creates a user key for the passphrase on this device and registers
// its wrapped form; the passphrase and the recovery key are not sent.
func (c *MeE2EInitCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	if k, err := b.GetMyE2EKey(client.Auxiliary(ctx)); err != nil {
		return err
	} else if k != nil {
		return argumentErrorf("you already have an end-to-end key: change its passphrase with \"me e2e change-passphrase\"")
	}
	passphrase, err := readNewPassphrase(env, c.PassphraseFile, "--passphrase-file")
	if err != nil {
		return err
	}
	_, rec, recovery, err := encryption.NewE2EUserKey(passphrase)
	if err != nil {
		return err
	}
	saved, err := newRecoveryKeyFile(c.RecoveryKeyOut, recovery)
	if err != nil {
		return err
	}
	k, err := b.CreateMyE2EKey(ctx, services.UserE2EKeyCreate{
		PassphraseKDF: services.Value(rec.PassphraseKDF), UMKByPassphrase: services.Value(encodeB64(rec.UMKByPassphrase)),
		UMKByRecovery: services.Value(encodeB64(rec.UMKByRecovery)), ECDHPrivateWrapped: services.Value(encodeB64(rec.ECDHPrivateWrapped)),
		ECDHPublicKey: services.Value(encodeB64(rec.ECDHPublicKey)),
	})
	if err != nil {
		saved.discard()
		return err
	}
	return printRecoveryKey(ctx, env, k, recovery, saved, "Created your end-to-end key")
}

// MeE2EChangePassphraseCmd changes the passphrase of the end-to-end key.
type MeE2EChangePassphraseCmd struct {
	remoteCommand
	Unlock            E2EUnlockFlags `embed:""`
	NewPassphraseFile *string        `name:"new-passphrase-file" placeholder:"FILE|-" help:"File with the new passphrase on its first line (default: ask twice on the terminal)"`
}

func (c *MeE2EChangePassphraseCmd) stdinArgs() []*string {
	return append(c.Unlock.files(), c.NewPassphraseFile)
}

// Run unlocks the key with the current passphrase (or the recovery key)
// and registers the key wrapped with the new passphrase.
func (c *MeE2EChangePassphraseCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, &c.Unlock)
	user, err := keys.unlocked(ctx)
	if err != nil {
		return err
	}
	passphrase, err := readNewPassphrase(env, c.NewPassphraseFile, "--new-passphrase-file")
	if err != nil {
		return err
	}
	kdf, wrapped, err := user.WrapPassphrase(passphrase)
	if err != nil {
		return err
	}
	k, err := b.UpdateMyE2EKey(ctx, services.UserE2EKeyUpdate{
		Version: services.Value(keys.record.Version), PassphraseKDF: services.Value(kdf), UMKByPassphrase: services.Value(encodeB64(wrapped)),
	})
	if err != nil {
		return err
	}
	env.Text("Changed the passphrase of your end-to-end key.")
	env.Quiet(k.Fingerprint)
	if env.Mode != modules.OutputJSON {
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	return env.JSONAt(k, loc)
}

// MeE2ERotateRecoveryKeyCmd issues a new recovery key.
type MeE2ERotateRecoveryKeyCmd struct {
	remoteCommand
	Unlock         E2EUnlockFlags `embed:""`
	RecoveryKeyOut *string        `name:"recovery-key-out" placeholder:"PATH" help:"Write the new recovery key to this file (readable by you only) instead of the standard output"`
	Reauth         ReauthFlags    `embed:""`
}

func (c *MeE2ERotateRecoveryKeyCmd) stdinArgs() []*string {
	return append(c.Unlock.files(), c.Reauth.ReauthPasswordFile)
}

// Run unlocks the key and registers it wrapped with a new recovery key,
// an important operation with the re-authentication.
func (c *MeE2ERotateRecoveryKeyCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(&c.Reauth)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, &c.Unlock)
	user, err := keys.unlocked(ctx)
	if err != nil {
		return err
	}
	recovery, wrapped, err := user.NewRecoveryKey()
	if err != nil {
		return err
	}
	saved, err := newRecoveryKeyFile(c.RecoveryKeyOut, recovery)
	if err != nil {
		return err
	}
	k, err := b.UpdateMyE2EKey(ctx, services.UserE2EKeyUpdate{
		Version: services.Value(keys.record.Version), UMKByRecovery: services.Value(encodeB64(wrapped)),
	})
	if err != nil {
		saved.discard()
		return err
	}
	return printRecoveryKey(ctx, env, k, recovery, saved, "Issued a new recovery key")
}

// MeE2EResetCmd revokes the end-to-end key.
type MeE2EResetCmd struct {
	remoteCommand
	Yes    bool        `short:"y" help:"Do not ask for confirmation"`
	Reauth ReauthFlags `embed:""`
}

func (c *MeE2EResetCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run revokes the key with the shares wrapped for it, an important
// operation with the re-authentication, after a confirmation.
func (c *MeE2EResetCmd) Run(env *Env) error {
	b, err := env.remoteBackend(&c.Reauth)
	if err != nil {
		return err
	}
	if err := env.confirm(c.Yes, "Revoke your end-to-end key? Files and links that only it can open stay locked for you"); err != nil {
		return err
	}
	if err := b.ResetMyE2EKey(context.Background()); err != nil {
		return err
	}
	env.Text("Revoked your end-to-end key. Create a new one with \"me e2e init\"; members then hand you the keys of your groups and links again.")
	env.Quiet("revoked")
	return env.JSON(map[string]bool{"revoked": true})
}

// MeGroupKeyCmd shows the key of a group, or makes a new generation.
type MeGroupKeyCmd struct {
	remoteCommand
	Group  string         `arg:"" placeholder:"GROUP" help:"Group, a name or ID"`
	Rekey  bool           `help:"Make a new generation of the key and hand it to every member with an end-to-end key"`
	Unlock E2EUnlockFlags `embed:""`
}

func (c *MeGroupKeyCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// groupKeyState is the state of the key of a group in the result of
// me group-key.
type groupKeyState struct {
	GroupID             int64         `json:"group_id"`
	GroupKeyID          *int64        `json:"group_key_id"`
	Fingerprint         *string       `json:"fingerprint"`
	Generations         int           `json:"generations"`
	Holders             int           `json:"holders"`
	Awaiting            int           `json:"awaiting_share"`
	E2ERekeySuggestedAt *i18n.UTCTime `json:"e2e_rekey_suggested_at"`
	Rekeyed             bool          `json:"rekeyed"`
}

// Run prints the state of the key; with --rekey it first makes a new
// generation, chained to the active one when the API key owner holds it.
func (c *MeGroupKeyCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, &c.Unlock)
	ring, err := keys.ring(ctx, id, false)
	if err != nil {
		return err
	}
	if c.Rekey {
		if _, err := keys.unlocked(ctx); err != nil {
			return err
		}
		var prev *encryption.E2EKeyPair
		var prevID int64
		if g := activeGeneration(ring); g != nil && ring.MyShare != nil && ring.MyShare.GroupKeyID == g.GroupKeyID {
			if prev, err = keys.groupGeneration(ctx, id, g.GroupKeyID); err != nil {
				return err
			}
			prevID = g.GroupKeyID
		}
		if _, err := keys.newGeneration(ctx, id, ring, prevID, prev); err != nil {
			return err
		}
		if ring, err = keys.ring(ctx, id, true); err != nil {
			return err
		}
	}
	st := groupKeyState{GroupID: id, Generations: len(ring.Generations), E2ERekeySuggestedAt: ring.E2ERekeySuggestedAt, Rekeyed: c.Rekey}
	if g := activeGeneration(ring); g != nil {
		st.GroupKeyID, st.Fingerprint = &g.GroupKeyID, &g.Fingerprint
	}
	for _, m := range ring.Members {
		switch m.E2EStatus {
		case e2eStatusReady:
			st.Holders++
		case e2eStatusAwaiting:
			st.Awaiting++
		}
	}
	if c.Rekey {
		env.Text("Made a new generation of the key of group %d.", id)
	}
	quiet := "-"
	if st.Fingerprint != nil {
		quiet = *st.Fingerprint
	}
	return printItem(ctx, env, st, quiet, func(loc *time.Location) [][2]string {
		gen, fp := "-", "-"
		if st.GroupKeyID != nil {
			gen, fp = idText(*st.GroupKeyID), *st.Fingerprint
		}
		return [][2]string{
			{"Group", idText(id)},
			{"Generation", gen},
			{"Fingerprint", fp},
			{"Generations", strconv.Itoa(st.Generations)},
			{"Holders", strconv.Itoa(st.Holders)},
			{"Awaiting share", strconv.Itoa(st.Awaiting)},
			{"Rekey suggested", tableTime(st.E2ERekeySuggestedAt, loc)},
		}
	})
}

// MeShareKeysCmd hands the keys that the API key owner holds to the
// recipients waiting for them.
type MeShareKeysCmd struct {
	remoteCommand
	Unlock E2EUnlockFlags `embed:""`
}

func (c *MeShareKeysCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// shareKeysResult is the result of me share-keys.
type shareKeysResult struct {
	GroupKeysCreated int `json:"group_keys_created"`
	GroupShares      int `json:"group_shares"`
	RequestShares    int `json:"request_shares"`
	Failed           int `json:"failed"`
}

// Run unlocks the key of the owner, makes the first generation of the key
// of each group that has none (or none that a member holds), then wraps
// the group keys for the members and the link keys for the recipients
// waiting for them. An item that fails is reported as a WARN and the
// others go on; any failure ends the command with ExitExec.
func (c *MeShareKeysCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, &c.Unlock)
	if _, err := keys.unlocked(ctx); err != nil {
		return err
	}
	pending, err := keys.pendingSharesAll(ctx)
	if err != nil {
		return err
	}
	var res shareKeysResult
	fail := func(what string, err error) {
		res.Failed++
		slog.Warn(what+" failed", "error", client.ExitErrorOf(err).Error())
	}
	for _, g := range append(pending.GroupsWithoutKey, pending.GroupsWithoutHolders...) {
		ring, err := keys.ring(ctx, g.ID, true)
		if err == nil {
			_, err = keys.newGeneration(ctx, g.ID, ring, 0, nil)
		}
		if err != nil {
			fail(fmt.Sprintf("the key of group %d", g.ID), err)
			continue
		}
		res.GroupKeysCreated++
	}
	if res.GroupKeysCreated > 0 {
		if pending, err = keys.pendingSharesAll(ctx); err != nil {
			return err
		}
	}
	for _, g := range pending.Groups {
		n, err := shareGroupKey(ctx, keys, g)
		if err != nil {
			fail(fmt.Sprintf("handing over the key of group %d", g.GroupID), err)
			continue
		}
		res.GroupShares += n
	}
	for _, r := range pending.Requests {
		n, err := shareRequestKey(ctx, keys, r)
		if err != nil {
			fail(fmt.Sprintf("handing over the key of link %d", r.FileRequestID), err)
			continue
		}
		res.RequestShares += n
	}
	env.Text("Created %d group keys, handed over %d group key shares and %d link key shares.", res.GroupKeysCreated, res.GroupShares, res.RequestShares)
	env.Quiet(strconv.Itoa(res.GroupShares + res.RequestShares))
	if err := env.JSON(res); err != nil {
		return err
	}
	if res.Failed > 0 {
		return modules.NewExitErrorf(modules.ExitExec, "%d keys could not be handed over", res.Failed)
	}
	return nil
}

// shareGroupKey wraps the generation of the key of the group of g for the
// members waiting for it and registers the shares; it returns their
// number.
func shareGroupKey(ctx context.Context, keys *e2eKeys, g services.PendingGroupShares) (int, error) {
	pair, err := keys.groupGeneration(ctx, g.GroupID, g.GroupKeyID)
	if err != nil {
		return 0, err
	}
	shares := make([]services.UserKeyShare, 0, len(g.Users))
	for _, u := range g.Users {
		w, err := sealForUser(pair, encryption.E2EPurposeGroupKeyShare, u)
		if err != nil {
			return 0, err
		}
		shares = append(shares, services.UserKeyShare{UserID: u.UserID, UserKeyID: u.UserKeyID, WrappedPrivateKey: w})
	}
	if len(shares) == 0 {
		return 0, nil
	}
	err = keys.b.ShareMyGroupKey(ctx, g.GroupID, services.GroupKeySharesInput{
		GroupKeyID: services.Value(g.GroupKeyID), Shares: services.Value(shares),
	})
	return len(shares), err
}

// shareRequestKey wraps the link key of r for the users and the groups
// waiting for it and registers the shares; it returns their number.
func shareRequestKey(ctx context.Context, keys *e2eKeys, r services.PendingRequestShares) (int, error) {
	pair, err := keys.requestKeyPair(ctx, r.FileRequestID, r.RequestKeyID)
	if err != nil {
		return 0, err
	}
	shares := make([]services.KeyShare, 0, len(r.Users)+len(r.Groups))
	for _, u := range r.Users {
		w, err := sealForUser(pair, encryption.E2EPurposeRequestKeyShare, u)
		if err != nil {
			return 0, err
		}
		shares = append(shares, services.KeyShare{UserID: u.UserID, UserKeyID: u.UserKeyID, WrappedPrivateKey: w})
	}
	for _, g := range r.Groups {
		pub, err := decodeB64(g.PublicKey)
		if err != nil {
			return 0, err
		}
		w, err := pair.SealFor(encryption.E2EPurposeRequestKeyGroupShare, pub)
		if err != nil {
			return 0, e2eFailure(fmt.Sprintf("the key of group %d", g.GroupID), err)
		}
		shares = append(shares, services.KeyShare{GroupID: g.GroupID, GroupKeyID: g.GroupKeyID, WrappedPrivateKey: encodeB64(w)})
	}
	if len(shares) == 0 {
		return 0, nil
	}
	err = keys.b.ShareFileRequestKey(ctx, r.FileRequestID, services.KeySharesInput{
		RequestKeyID: services.Value(r.RequestKeyID), Shares: services.Value(shares),
	})
	return len(shares), err
}

// sealForUser returns the private key of pair wrapped for purpose with the
// end-to-end key of u, in base64url.
func sealForUser(pair *encryption.E2EKeyPair, purpose encryption.E2EPurpose, u services.PendingUser) (string, error) {
	pub, err := decodeB64(u.ECDHPublicKey)
	if err != nil {
		return "", err
	}
	w, err := pair.SealFor(purpose, pub)
	if err != nil {
		return "", e2eFailure(fmt.Sprintf("the end-to-end key of user %d", u.UserID), err)
	}
	return encodeB64(w), nil
}
