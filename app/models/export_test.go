package models

// PlanQuery is a statement and its arguments, for the query plan checks.
type PlanQuery struct {
	SQL  string
	Args []any
}

// FileListQueries returns the statements that ListFiles runs for f and
// page, selecting only the id.
func FileListQueries(f FileFilter, page FilePage) []PlanQuery {
	where, ok := f.where()
	if !ok {
		return nil
	}
	return planQueries(pageQueries("id", where, page))
}

// FileCountQuery returns the statement of CountFiles for f.
func FileCountQuery(f FileFilter) PlanQuery {
	where, _ := f.where()
	return PlanQuery{`SELECT count(*) FROM files WHERE ` + where.String(), where.args}
}

// PageQueries returns the statements of one page of the files that match
// where with args, in the way of ListFiles.
func PageQueries(where string, args []any, page FilePage) []PlanQuery {
	return planQueries(pageQueries("id", sqlWhere{conds: []string{where}, args: args}, page))
}

func planQueries(qs []sqlQuery) []PlanQuery {
	out := make([]PlanQuery, len(qs))
	for i, q := range qs {
		out[i] = PlanQuery{q.sql, q.args}
	}
	return out
}
