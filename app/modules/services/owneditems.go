package services

import (
	"context"
	"database/sql"
	"slices"

	"secure_hands/app/models"
)

// ownedChoice is how the deletion of a user or a group handles the files
// and the links that it owns.
type ownedChoice struct {
	// how is OwnedDelete, OwnedMoveToShared, OwnedTransfer or "", and
	// field the name of its query parameter (files or items).
	how   string
	field string
	// received is ReceivedDelete, ReceivedMove or "" for the received files
	// of the links that OwnedDelete deletes.
	received string
	// to is the destination of OwnedTransfer.
	to models.ItemOwner
	// receiver is the user that received files move to for the CLI in
	// local mode.
	receiver int64
}

// ownedResult is the outcome of handling the files and the links of a
// deleted user or group.
type ownedResult struct {
	// aborted is the number of the open uploads it revoked.
	aborted int64
	// changed reports whether it changed anything.
	changed bool
	// receiver is the user that received files moved to, 0 when none
	// moved.
	receiver int64
}

// disposeOwned handles, in tx at now, the files and the links of owner
// that are not deleted, as c chooses for the deletion by actor; how is
// required when there are any (validation_failed). A completing upload of
// one of the links is state_conflict (upload_finalizing).
//
//   - OwnedDelete deletes the files and the links with the grace period of
//     each (no restore: the owner is gone) and revokes the open uploads of
//     the links. The received files of the links follow c.received, which is
//     required when there are any: deleted with them, or moved to the
//     executor (receiverOf) as received files without a link, with the
//     link keys of their envelopes detached for the executor.
//   - OwnedMoveToShared moves the sent files and the links to the shared
//     area, recording the executor as the user who moved them without
//     making the executor a member of the links, and the received files
//     without a link to the executor (receiverOf).
//   - OwnedTransfer gives all of them to c.to, which stops being a member of
//     the links (request.member_remove for each link in audit).
func disposeOwned(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, owner models.ItemOwner, c ownedChoice,
	now int64) (ownedResult, error) {
	var out ownedResult
	files, err := models.CountOwnedFiles(ctx, tx, owner)
	if err != nil {
		return out, err
	}
	links, err := models.ListOwnedFileRequestIDs(ctx, tx, owner)
	if err != nil {
		return out, err
	}
	if files == 0 && len(links) == 0 {
		return out, nil
	}
	if c.how == "" {
		return out, Invalid(Field(c.field, RuleRequired))
	}
	if n, err := models.CountRequestsFinalizingUploads(ctx, tx, links); err != nil {
		return out, err
	} else if n > 0 {
		return out, StateConflict(ReasonUploadFinalizing, "an upload of a link is completing", uploadFinalizingRetryAfter)
	}
	by := actorUserID(actor)
	receiver := func() (int64, error) {
		id, err := receiverOf(ctx, tx, actor, c.receiver)
		if err == nil && owner.UserID != 0 && id == owner.UserID {
			err = Invalid(Field(toUserIDField, RuleNotAllowed))
		}
		return id, err
	}
	out.changed = true
	switch c.how {
	case OwnedDelete:
		received, _, err := models.SumRequestsReceivedFiles(ctx, tx, links)
		if err != nil {
			return out, err
		}
		if received > 0 {
			switch c.received {
			case ReceivedDelete:
				_, err = models.DeleteRequestFiles(ctx, tx, links, by, now)
			case ReceivedMove:
				if out.receiver, err = receiver(); err == nil {
					if err = models.DetachRequestKeys(ctx, tx, links, out.receiver, now); err == nil {
						_, err = models.MoveRequestFiles(ctx, tx, links, out.receiver, now)
					}
				}
			default:
				err = Invalid(Field(receivedField, RuleRequired))
			}
			if err != nil {
				return out, err
			}
		}
		if out.aborted, err = models.AbortRequestUploadSessions(ctx, tx, links, CodeUploadRevoked, now); err != nil {
			return out, err
		}
		if _, err := models.DeleteOwnedFiles(ctx, tx, owner, by, now); err != nil {
			return out, err
		}
		if _, err := models.DeleteOwnedFileRequests(ctx, tx, owner, by, now); err != nil {
			return out, err
		}
	case OwnedMoveToShared:
		if _, err := models.MoveOwnedFiles(ctx, tx, owner, false, 0, 0, by, now); err != nil {
			return out, err
		}
		if left, err := models.CountOwnedFiles(ctx, tx, owner); err != nil {
			return out, err
		} else if left > 0 {
			if out.receiver, err = receiver(); err != nil {
				return out, err
			}
			if _, err := models.MoveOwnedFiles(ctx, tx, owner, true, out.receiver, 0, nil, now); err != nil {
				return out, err
			}
		}
		if _, err := models.TransferOwnedFileRequests(ctx, tx, owner, 0, 0, by, now); err != nil {
			return out, err
		}
	case OwnedTransfer:
		for _, received := range []bool{false, true} {
			if _, err := models.MoveOwnedFiles(ctx, tx, owner, received, c.to.UserID, c.to.GroupID, nil, now); err != nil {
				return out, err
			}
		}
		if err := removeOwnedLinksMember(ctx, tx, audit, actor, owner, c.to); err != nil {
			return out, err
		}
		if _, err := models.TransferOwnedFileRequests(ctx, tx, owner, c.to.UserID, c.to.GroupID, nil, now); err != nil {
			return out, requestTriggerError(err)
		}
	}
	return out, nil
}

// removeOwnedLinksMember removes the user or the group of to from the
// members of the links of owner that are not deleted, recording
// request.member_remove for each link it was a member of.
func removeOwnedLinksMember(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, owner, to models.ItemOwner) error {
	memberType, id := "user", to.UserID
	var links []int64
	var err error
	if to.GroupID != 0 {
		memberType, id = "group", to.GroupID
		links, err = models.DeleteOwnedFileRequestsMemberGroup(ctx, tx, owner, id)
	} else {
		links, err = models.DeleteOwnedFileRequestsMember(ctx, tx, owner, id)
	}
	if err != nil {
		return err
	}
	slices.Sort(links)
	for _, link := range links {
		if err := audit.add(ctx, tx, actor, memberEvent(ActionRequestMemberRemove, link, memberType, id)); err != nil {
			return err
		}
	}
	return nil
}
