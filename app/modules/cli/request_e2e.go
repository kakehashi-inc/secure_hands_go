package cli

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// linkKeyPlan is who receives the key of a link: the API key owner when
// self, and the groups that are recipients of the link.
type linkKeyPlan struct {
	self   bool
	groups []int64
}

// newLinkKey returns a new key pair of a link as its e2e_key: wrapped for
// the API key owner when plan.self, and for each group of plan.groups that
// the owner belongs to and whose key has an active generation. It also
// returns the groups of plan.groups left waiting for a share. An owner
// without an end-to-end key is an ExitError with ExitArgument.
func newLinkKey(ctx context.Context, keys *e2eKeys, plan linkKeyPlan) (services.RequestE2EKeyInput, []int64, error) {
	var none services.RequestE2EKeyInput
	rec, err := keys.ownKey(ctx)
	if err != nil {
		return none, nil, err
	}
	if rec == nil {
		return none, nil, argumentErrorf("%s", e2eNoKeyMessage)
	}
	me, err := keys.me(ctx)
	if err != nil {
		return none, nil, err
	}
	list, err := keys.myGroupList(ctx)
	if err != nil && !lacksScope(err) {
		return none, nil, err
	}
	var groups []groupRecipient
	var waiting []int64
	for _, id := range plan.groups {
		i := slices.IndexFunc(list.Items, func(g services.MyGroup) bool { return g.ID == id })
		if i < 0 || list.Items[i].E2EKey == nil {
			waiting = append(waiting, id)
			continue
		}
		groups = append(groups, groupRecipient{id: id, key: *list.Items[i].E2EKey})
	}
	pair, err := encryption.NewE2EKeyPair()
	if err != nil {
		return none, nil, err
	}
	shares, err := linkKeyShares(pair, me.ID, rec, plan.self, groups)
	if err != nil {
		return none, nil, err
	}
	return services.RequestE2EKeyInput{PublicKey: services.Value(encodeB64(pair.PublicKey())), Shares: services.Value(shares)}, waiting, nil
}

// createPlan returns who receives the key of a new link with the owner and
// the members of in.
func createPlan(ctx context.Context, keys *e2eKeys, in services.FileRequestCreate) (linkKeyPlan, error) {
	me, err := keys.me(ctx)
	if err != nil {
		return linkKeyPlan{}, err
	}
	admin := me.Role == models.RoleAdmin
	plan := linkKeyPlan{
		self: admin || (!in.Shared.Present() && !in.OwnerGroupID.Present()) ||
			slices.Contains(in.MemberUserIDs.Value, me.ID) ||
			slices.ContainsFunc(in.MemberEmails.Value, func(e string) bool { return strings.EqualFold(e, me.Email) }),
	}
	if in.OwnerGroupID.Present() {
		plan.groups = append(plan.groups, in.OwnerGroupID.Value)
	}
	for _, id := range in.MemberGroupIDs.Value {
		if !slices.Contains(plan.groups, id) {
			plan.groups = append(plan.groups, id)
		}
	}
	return plan, nil
}

// editPlan returns who receives the key of the link r from its owner and
// whether the API key owner is a member of it.
func editPlan(ctx context.Context, keys *e2eKeys, r services.FileRequest) (linkKeyPlan, error) {
	me, err := keys.me(ctx)
	if err != nil {
		return linkKeyPlan{}, err
	}
	admin := me.Role == models.RoleAdmin
	plan := linkKeyPlan{self: admin || r.IsMember || (r.OwnerUser != nil && r.OwnerUser.ID == me.ID)}
	if r.OwnerGroup != nil {
		plan.groups = append(plan.groups, r.OwnerGroup.ID)
	}
	return plan, nil
}

// printWaiting reports the groups of a new link key left waiting for a
// share, and how the other recipients receive it when others.
func printWaiting(env *Env, waiting []int64, others bool) {
	if len(waiting) > 0 {
		ids := make([]string, len(waiting))
		for i, id := range waiting {
			ids[i] = idText(id)
		}
		env.Text("Groups waiting for the key of the link: %s.", strings.Join(ids, ", "))
	}
	if len(waiting) > 0 || others {
		env.Text("Recipients without a share receive the key when a holder runs \"me share-keys\".")
	}
}

// RequestRecipientsCmd lists the recipients of the key of a link.
type RequestRecipientsCmd struct {
	remoteCommand
	ID string `arg:"" placeholder:"ID" help:"ID of the link"`
}

// Run prints the recipients of the key of the link: TYPE (user or group),
// ID, NAME, SOURCE (why it receives the key) and STATUS (ready,
// awaiting_share, no_e2e_key or no_group_key); -q prints user:ID and
// group:ID. A user that the caller may not see is "(another user)".
func (c *RequestRecipientsCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	list, err := b.ListFileRequestKeyRecipients(ctx, id)
	if err != nil {
		return err
	}
	rows := [][]string{{"TYPE", "ID", "NAME", "SOURCE", "STATUS"}}
	for _, r := range list.Items {
		ref, name := "-", "(another user)"
		switch {
		case r.User != nil:
			ref, name = idText(r.User.ID), r.User.DisplayName
			env.Quiet("user:" + ref)
		case r.Group != nil:
			ref, name = idText(r.Group.ID), r.Group.Name
			env.Quiet("group:" + ref)
		}
		rows = append(rows, []string{r.Kind, ref, name, r.Source, r.E2EStatus})
	}
	env.Table(rows)
	return env.JSON(list)
}

// RequestShareKeysCmd hands the key of a link to its recipients waiting
// for it.
type RequestShareKeysCmd struct {
	remoteCommand
	ID     string         `arg:"" placeholder:"ID" help:"ID of the link"`
	Unlock E2EUnlockFlags `embed:""`
}

func (c *RequestShareKeysCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// requestShareResult is the result of request share-keys.
type requestShareResult struct {
	RequestShares int `json:"request_shares"`
	Failed        int `json:"failed"`
}

// Run unlocks the key of the owner and wraps each key of the link that the
// owner can open for the users and the groups waiting for it (GET
// /me/e2e-key/pending-shares). A key that fails is reported as a WARN and
// the others go on; any failure ends the command with ExitExec.
func (c *RequestShareKeysCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, &c.Unlock)
	if _, err := keys.unlocked(ctx); err != nil {
		return err
	}
	res, err := shareLinkPending(ctx, keys, id)
	if err != nil {
		return err
	}
	env.Text("Handed over %d link key shares.", res.RequestShares)
	env.Quiet(strconv.Itoa(res.RequestShares))
	if err := env.JSON(res); err != nil {
		return err
	}
	if res.Failed > 0 {
		return modules.NewExitErrorf(modules.ExitExec, "%d keys could not be handed over", res.Failed)
	}
	return nil
}

// shareLinkPending wraps each key of the link with id that keys opens for
// the users and the groups waiting for it (GET
// /me/e2e-key/pending-shares) and registers the shares. A key that fails is
// reported as a WARN and counted; the others go on.
func shareLinkPending(ctx context.Context, keys *e2eKeys, id int64) (requestShareResult, error) {
	var res requestShareResult
	pending, err := keys.pendingSharesAll(ctx)
	if err != nil {
		return res, err
	}
	for _, r := range pending.Requests {
		if r.FileRequestID != id {
			continue
		}
		n, err := shareRequestKey(ctx, keys, r)
		if err != nil {
			res.Failed++
			slog.Warn(fmt.Sprintf("handing over the key %d of link %d failed", r.RequestKeyID, id), "error", client.ExitErrorOf(err).Error())
			continue
		}
		res.RequestShares += n
	}
	return res, nil
}

// RequestRekeyCmd makes a new key for links.
type RequestRekeyCmd struct {
	remoteCommand
	IDs []string `arg:"" name:"id" placeholder:"ID" help:"IDs of the links"`
}

// rekeyedLink is an item of the JSON result of request rekey.
type rekeyedLink struct {
	ID            int64   `json:"id"`
	RequestKeyID  int64   `json:"request_key_id"`
	Fingerprint   string  `json:"fingerprint"`
	WaitingGroups []int64 `json:"waiting_groups"`
}

// Run makes a new key pair for each link on this device, wraps it as
// request create --e2e does, and registers it (POST
// /file-requests/{id}/keys). The earlier keys stay with their shares, so
// the files received so far keep opening. Each link that fails is
// reported and the others go on.
func (c *RequestRekeyCmd) Run(env *Env) error {
	ctx := context.Background()
	ids := make([]int64, 0, len(c.IDs))
	for _, a := range c.IDs {
		id, err := requestID(a)
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	keys := newE2EKeys(env, b, nil)
	results := &itemResults{env: env}
	done := []rekeyedLink{}
	for _, id := range ids {
		item, err := rekeyLink(ctx, env, keys, id)
		if err != nil {
			results.fail("link "+idText(id), err)
			continue
		}
		results.succeeded()
		done = append(done, item)
	}
	if err := env.JSON(done); err != nil {
		return err
	}
	return results.err()
}

// rekeyLink makes and registers a new key for the link with id and prints
// its fingerprint and the groups left waiting.
func rekeyLink(ctx context.Context, env *Env, keys *e2eKeys, id int64) (rekeyedLink, error) {
	r, err := keys.b.GetFileRequest(ctx, id)
	if err != nil {
		return rekeyedLink{}, err
	}
	plan, err := editPlan(ctx, keys, r)
	if err != nil {
		return rekeyedLink{}, err
	}
	key, waiting, err := newLinkKey(ctx, keys, plan)
	if err != nil {
		return rekeyedLink{}, err
	}
	r, err = keys.b.RotateFileRequestKey(ctx, id, services.RequestKeyRotate{E2EKey: services.Value(key)})
	if err != nil {
		return rekeyedLink{}, err
	}
	if r.E2EKey == nil {
		return rekeyedLink{}, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	item := rekeyedLink{ID: id, RequestKeyID: r.E2EKey.RequestKeyID, Fingerprint: r.E2EKey.Fingerprint, WaitingGroups: waiting}
	if item.WaitingGroups == nil {
		item.WaitingGroups = []int64{}
	}
	env.Text("Made a new key for link %d (fingerprint %s).", id, item.Fingerprint)
	env.Quiet(idText(id))
	printWaiting(env, waiting, true)
	return item, nil
}
