package modules

import (
	"context"
	"database/sql/driver"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"secure_hands/app/models"
)

// writeGate gives the writes of one connection pool the database in turn: a
// write transaction holds it from its BEGIN to its end, and a write
// statement outside a transaction while the statement runs. Writers wait in
// the order they arrived, for at most busyTimeout; the writes of other
// processes are left to the busy timeout of SQLite.
type writeGate struct {
	slot chan struct{}
}

func newWriteGate() *writeGate {
	return &writeGate{slot: make(chan struct{}, 1)}
}

// acquire waits for the turn of a writer. A wait longer than busyTimeout
// is models.ErrWriteBusy, and a ctx that ends first its error.
func (g *writeGate) acquire(ctx context.Context) error {
	select {
	case g.slot <- struct{}{}:
		return nil
	default:
	}
	timer := time.NewTimer(busyTimeout)
	defer timer.Stop()
	select {
	case g.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return models.ErrWriteBusy
	}
}

// release ends the turn of the writer that holds the gate. When a waiting
// writer took the gate over, the calling goroutine yields its processor so
// that the writer runs at once instead of after the caller's next wait.
func (g *writeGate) release() {
	<-g.slot
	if len(g.slot) == cap(g.slot) {
		runtime.Gosched()
	}
}

// sqliteConn is the set of interfaces that every connection of the SQLite
// driver implements and that database/sql uses.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// sqliteStmt is the set of interfaces that every prepared statement of the
// SQLite driver implements.
type sqliteStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

// gatedConnector opens the connections of a pool whose writes share gate.
type gatedConnector struct {
	driver.Connector
	gate *writeGate
}

// Connect opens a connection that takes the gate for its writes.
func (c *gatedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	sc, ok := conn.(sqliteConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("the SQLite connection %T lacks an interface of database/sql", conn)
	}
	return &gatedConn{sqliteConn: sc, gate: c.gate}, nil
}

// gatedConn is a connection that holds the gate of its pool during its
// writes. database/sql uses a connection from one goroutine at a time.
type gatedConn struct {
	sqliteConn
	gate *writeGate
	// tx is the transaction in progress, and holds whether it holds the
	// gate.
	tx    *gatedTx
	holds bool
}

// Unwrap returns the connection of the driver.
func (c *gatedConn) Unwrap() driver.Conn {
	return c.sqliteConn
}

// Begin starts a write transaction.
func (c *gatedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// BeginTx starts a transaction; a transaction that is not read-only first
// waits for the gate and holds it until its end.
func (c *gatedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.tx != nil {
		return c.sqliteConn.BeginTx(ctx, opts)
	}
	write := !opts.ReadOnly
	if write {
		if err := c.gate.acquire(ctx); err != nil {
			return nil, err
		}
	}
	tx, err := c.sqliteConn.BeginTx(ctx, opts)
	if err != nil {
		if write {
			c.gate.release()
		}
		return nil, err
	}
	c.tx = &gatedTx{Tx: tx, conn: c}
	c.holds = write
	return c.tx, nil
}

// endTx forgets the transaction t and releases the gate it held.
func (c *gatedConn) endTx(t *gatedTx) {
	if c.tx != t {
		return
	}
	if c.holds {
		c.gate.release()
	}
	c.tx, c.holds = nil, false
}

// enter takes the gate for a statement outside a transaction that is not
// a read, and returns the function that releases it (nil when the gate is
// not taken).
func (c *gatedConn) enter(ctx context.Context, read bool) (func(), error) {
	if c.tx != nil || read {
		return nil, nil
	}
	if err := c.gate.acquire(ctx); err != nil {
		return nil, err
	}
	return c.gate.release, nil
}

// ExecContext runs query, holding the gate while a write outside a
// transaction runs.
func (c *gatedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	release, err := c.enter(ctx, readStatement(query))
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	return c.sqliteConn.ExecContext(ctx, query, args)
}

// QueryContext runs query, holding the gate until its rows are closed when
// it is a write outside a transaction.
func (c *gatedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	release, err := c.enter(ctx, readStatement(query))
	if err != nil {
		return nil, err
	}
	rows, err := c.sqliteConn.QueryContext(ctx, query, args)
	return gatedResult(rows, err, release)
}

// Prepare prepares query.
func (c *gatedConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

// PrepareContext prepares query as a statement that holds the gate as
// ExecContext and QueryContext do.
func (c *gatedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.sqliteConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	ss, ok := stmt.(sqliteStmt)
	if !ok {
		_ = stmt.Close()
		return nil, fmt.Errorf("the SQLite statement %T lacks an interface of database/sql", stmt)
	}
	return &gatedStmt{sqliteStmt: ss, conn: c, read: readStatement(query)}, nil
}

// Close closes the connection and releases the gate of a transaction left
// open.
func (c *gatedConn) Close() error {
	err := c.sqliteConn.Close()
	if c.tx != nil {
		c.endTx(c.tx)
	}
	return err
}

// gatedResult returns rows, closing which calls release (when not nil); on
// err it calls release at once.
func gatedResult(rows driver.Rows, err error, release func()) (driver.Rows, error) {
	if release == nil {
		return rows, err
	}
	if err != nil {
		release()
		return nil, err
	}
	return &gatedRows{Rows: rows, release: release}, nil
}

// gatedTx is a transaction of a gatedConn.
type gatedTx struct {
	driver.Tx
	conn *gatedConn
}

// Commit commits the transaction and ends its turn.
func (t *gatedTx) Commit() error {
	defer t.conn.endTx(t)
	return t.Tx.Commit()
}

// Rollback rolls the transaction back and ends its turn.
func (t *gatedTx) Rollback() error {
	defer t.conn.endTx(t)
	return t.Tx.Rollback()
}

// gatedStmt is a prepared statement of a gatedConn.
type gatedStmt struct {
	sqliteStmt
	conn *gatedConn
	read bool
}

// Exec runs the statement.
func (s *gatedStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), namedValues(args))
}

// Query runs the statement.
func (s *gatedStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), namedValues(args))
}

// ExecContext runs the statement, holding the gate while a write outside
// a transaction runs.
func (s *gatedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	release, err := s.conn.enter(ctx, s.read)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	return s.sqliteStmt.ExecContext(ctx, args)
}

// QueryContext runs the statement, holding the gate until its rows are
// closed when it is a write outside a transaction.
func (s *gatedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	release, err := s.conn.enter(ctx, s.read)
	if err != nil {
		return nil, err
	}
	rows, err := s.sqliteStmt.QueryContext(ctx, args)
	return gatedResult(rows, err, release)
}

// namedValues numbers the positional values args.
func namedValues(args []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(args))
	for i, v := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

// gatedRows are the rows of a write that holds the gate until they are
// closed.
type gatedRows struct {
	driver.Rows
	release func()
}

// Close closes the rows and releases the gate once.
func (r *gatedRows) Close() error {
	err := r.Rows.Close()
	if r.release != nil {
		r.release()
		r.release = nil
	}
	return err
}

// writeKeywords are the keywords that make a statement that starts with
// WITH a write.
var writeKeywords = []string{"INSERT", "UPDATE", "DELETE", "REPLACE"}

// readStatement reports whether query only reads: its first keyword, after
// blanks and comments, is SELECT, VALUES or EXPLAIN, or WITH without a
// word of writeKeywords in the statement. Every other statement counts as
// a write.
func readStatement(query string) bool {
	rest := skipBlanksAndComments(query)
	end := strings.IndexFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) })
	if end < 0 {
		end = len(rest)
	}
	switch strings.ToUpper(rest[:end]) {
	case "SELECT", "VALUES", "EXPLAIN":
		return true
	case "WITH":
		for _, word := range strings.FieldsFunc(strings.ToUpper(rest), func(r rune) bool {
			return !unicode.IsLetter(r) && r != '_'
		}) {
			if slices.Contains(writeKeywords, word) {
				return false
			}
		}
		return true
	}
	return false
}

// skipBlanksAndComments returns query without its leading blanks, line
// comments (-- to the end of the line) and block comments.
func skipBlanksAndComments(query string) string {
	for {
		query = strings.TrimLeftFunc(query, unicode.IsSpace)
		switch {
		case strings.HasPrefix(query, "--"):
			_, after, found := strings.Cut(query, "\n")
			if !found {
				return ""
			}
			query = after
		case strings.HasPrefix(query, "/*"):
			_, after, found := strings.Cut(query[2:], "*/")
			if !found {
				return ""
			}
			query = after
		default:
			return query
		}
	}
}
