package services

import (
	"context"
	"slices"

	"secure_hands/app/models"
)

// e2eLoss tells which end-to-end encrypted files of a scope nobody could
// decrypt before a change, so that the files that become undecryptable
// through the change can be counted afterwards in the same transaction.
type e2eLoss struct {
	files  []int64
	before []int64
}

// startE2ELoss reads, before a change, the end-to-end encrypted files of
// scope and those of them that are undecryptable already.
func startE2ELoss(ctx context.Context, q models.Querier, scope models.E2EScope) (*e2eLoss, error) {
	files, err := models.ListE2EScopeFiles(ctx, q, scope)
	if err != nil {
		return nil, err
	}
	before, err := models.ListUndecryptableE2EFiles(ctx, q, files)
	if err != nil {
		return nil, err
	}
	return &e2eLoss{files: files, before: before}, nil
}

// lost returns the sent and the received files of the scope that became
// undecryptable since startE2ELoss.
func (l *e2eLoss) lost(ctx context.Context, q models.Querier) (sent, received int64, err error) {
	after, err := models.ListUndecryptableE2EFiles(ctx, q, l.files)
	if err != nil {
		return 0, 0, err
	}
	var ids []int64
	for _, id := range after {
		if !slices.Contains(l.before, id) {
			ids = append(ids, id)
		}
	}
	received, sent, err = models.CountReceived(ctx, q, ids)
	return sent, received, err
}

// lossError returns the state_conflict of reason with the counts of the
// files that became undecryptable (params files and received_files).
func lossError(reason string, sent, received int64) error {
	e := StateConflict(reason, "end-to-end encrypted files would become undecryptable", 0)
	e.Params["files"], e.Params["received_files"] = sent, received
	return e
}

// refuse returns state_conflict last_key_holder when the change made files
// of the scope undecryptable.
func (l *e2eLoss) refuse(ctx context.Context, q models.Querier) error {
	sent, received, err := l.lost(ctx, q)
	if err != nil || sent+received == 0 {
		return err
	}
	return lossError(ReasonLastKeyHolder, sent, received)
}

// confirm returns state_conflict e2e_loss_not_accepted when the change made
// files of the scope undecryptable and accepted is not set.
func (l *e2eLoss) confirm(ctx context.Context, q models.Querier, accepted bool) error {
	if accepted {
		return nil
	}
	sent, received, err := l.lost(ctx, q)
	if err != nil || sent+received == 0 {
		return err
	}
	return lossError(ReasonE2ELossNotAccepted, sent, received)
}
