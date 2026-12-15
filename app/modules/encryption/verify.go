package encryption

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// Messages of VerifyDatabase. Both ask for the secret.key that belongs to
// the database, since a key is never created again for a set-up database.
const (
	mismatchMessage = "secret.key does not belong to this database; restore the matching secret.key from your backup"
	lacksMessage    = "secret.key lacks key generations used by the database: %s; restore the matching secret.key from your backup"
)

// VerifyDatabase checks that k is the keyring of the set-up database q. The
// checks run in this order, and the first failure is an ExitError with
// ExitConfig:
//
//  1. system_state.setup_completed_at is set (otherwise NotSetUpMessage).
//  2. system_state.keyring_id, decoded to 16 bytes, equals the keyring
//     identifier.
//  3. Every generation the database refers to is in k: blobs.kek_id,
//     upload_sessions.kek_id, the generation at the start of every encrypted
//     column (users, api_keys, storage_backends), of every encrypted setting
//     and of the key canary.
//  4. system_state.key_canary decrypts to CanaryPlaintext.
//
// A failure to read the database is an ExitError with ExitConfig as well.
func VerifyDatabase(ctx context.Context, q models.Querier, k *Keyring) error {
	if err := verifyDatabase(ctx, q, k); err != nil {
		var exitErr *modules.ExitError
		if !errors.As(err, &exitErr) {
			return modules.NewExitErrorf(modules.ExitConfig, "failed to check secret.key against the database: %v", err)
		}
		return err
	}
	return nil
}

// verifyDatabase runs the checks of VerifyDatabase and returns a failure to
// read the database as it is.
func verifyDatabase(ctx context.Context, q models.Querier, k *Keyring) error {
	state, err := models.GetSystemState(ctx, q)
	if err != nil {
		return err
	}
	if state.SetupCompletedAt == nil {
		return modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	if state.KeyringID == nil || state.KeyCanary == nil {
		return modules.NewExitError(modules.ExitConfig, mismatchMessage)
	}
	id, err := hex.DecodeString(*state.KeyringID)
	if err != nil || !bytes.Equal(id, k.state().id) {
		return modules.NewExitError(modules.ExitConfig, mismatchMessage)
	}
	used, err := usedGenerations(ctx, q, state.KeyCanary)
	if err != nil {
		return err
	}
	var missing []string
	for _, num := range used {
		if !k.HasGeneration(num) {
			missing = append(missing, strconv.FormatUint(uint64(num), 10))
		}
	}
	if len(missing) > 0 {
		return modules.NewExitErrorf(modules.ExitConfig, lacksMessage, strings.Join(missing, ", "))
	}
	if !k.canaryMatches(state.KeyCanary) {
		return modules.NewExitError(modules.ExitConfig, mismatchMessage)
	}
	return nil
}

// Sync makes k follow the current generation that the database records: it
// reads the generation at the start of system_state.key_canary through q
// and checks that the current generation of k may write values (writesFor).
// When it may not, Sync reads secret.key again from the data directory of
// k and checks again. Call it first in a transaction that writes an
// encrypted value or a MAC, so that a write made after key rotate
// re-created the canary uses the new generation. A canary of a newer
// generation than the current one, or of a generation that k lacks, is an
// error, also for a keyring that was not read from a data directory. A
// database without a canary (one that setup has not completed) has nothing
// to follow.
func (k *Keyring) Sync(ctx context.Context, q models.Querier) error {
	state, err := models.GetSystemState(ctx, q)
	if err != nil || state.KeyCanary == nil {
		return err
	}
	num, err := SealedGeneration(state.KeyCanary)
	if err != nil {
		return fmt.Errorf("system_state.key_canary: %w", err)
	}
	if k.state().writesFor(num) {
		return nil
	}
	if k.dir != "" {
		if err := k.reload(func(st *keyState) bool { return !st.writesFor(num) }); err != nil {
			return err
		}
	}
	st := k.state()
	switch {
	case st.writesFor(num):
		return nil
	case num > st.current:
		return fmt.Errorf("the database uses key generation %d, but the current generation of secret.key is %d", num, st.current)
	default:
		return fmt.Errorf("the database uses key generation %d, which secret.key lacks", num)
	}
}

// writesFor reports whether values written with the current generation of
// st suit a database whose key canary has generation canary: the canary has
// the current generation, or an older generation that st holds (secret.key
// gained its current generation before the canary was re-created with it).
func (st *keyState) writesFor(canary uint32) bool {
	if canary == st.current {
		return true
	}
	_, ok := st.generations[canary]
	return ok && canary < st.current
}

// usedGenerations returns, in ascending order, every generation that the
// database refers to, including the generation of canary. Of the settings,
// only the values of secret settings count. Encrypted values too short to
// hold a generation are skipped; decrypting them fails later.
func usedGenerations(ctx context.Context, q models.Querier, canary []byte) ([]uint32, error) {
	seen := map[uint32]bool{}
	add := func(num int64) {
		if num >= 0 && num <= MaxGeneration {
			seen[uint32(num)] = true
		}
	}
	addHead := func(sealed []byte) {
		if num, err := SealedGeneration(sealed); err == nil {
			seen[num] = true
		}
	}
	addHead(canary)
	for _, list := range []func(context.Context, models.Querier) ([]int64, error){
		models.ListBlobKEKIDs, models.ListUploadSessionKEKIDs,
	} {
		ids, err := list(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			add(id)
		}
	}
	for _, list := range []func(context.Context, models.Querier, int) ([][]byte, error){
		models.ListUserEncryptedHeads, models.ListAPIKeyEncryptedHeads, models.ListStorageBackendEncryptedHeads,
	} {
		heads, err := list(ctx, q, GenerationSize)
		if err != nil {
			return nil, err
		}
		for _, h := range heads {
			addHead(h)
		}
	}
	rows, err := models.ListSettings(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("failed to read settings: %w", err)
	}
	for _, s := range rows {
		if !IsSecretSetting(s.Key) {
			continue
		}
		if sealed, err := DecodeText(s.Value); err == nil {
			addHead(sealed)
		}
	}
	nums := make([]uint32, 0, len(seen))
	for num := range seen {
		nums = append(nums, num)
	}
	slices.Sort(nums)
	return nums, nil
}

// IsSecretSetting reports whether key is a defined setting of the secret
// kind, whose stored value is encrypted. Other settings may hold any text,
// including text in the form of an encrypted value.
func IsSecretSetting(key string) bool {
	d, ok := settings.Lookup(key)
	return ok && d.Secret()
}
