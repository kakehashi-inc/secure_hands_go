package models

// LogPosition is the place of a row of audit_logs or access_logs in the
// order of the log lists: the newest first by occurred_at, then by id.
type LogPosition struct {
	OccurredAt int64
	ID         int64
}

// addTo adds to w the condition that a row comes after p in the order of
// the log lists; a nil p adds nothing.
func (p *LogPosition) addTo(w *sqlWhere) {
	if p == nil {
		return
	}
	w.add("(occurred_at < ? OR (occurred_at = ? AND id < ?))", p.OccurredAt, p.OccurredAt, p.ID)
}

// logPeriod adds to w the bounds of occurred_at that are set, both
// included.
func logPeriod(w *sqlWhere, from, to *int64) {
	if from != nil {
		w.add("occurred_at >= ?", *from)
	}
	if to != nil {
		w.add("occurred_at <= ?", *to)
	}
}

// addIPPresence adds to w the condition that col has an IP and, with
// onlyFull, that the IP is a full address rather than a truncated network.
func addIPPresence(w *sqlWhere, col string, onlyFull bool) {
	w.add(col + " IS NOT NULL")
	if onlyFull {
		w.add("instr(" + col + ", '/') = 0")
	}
}
