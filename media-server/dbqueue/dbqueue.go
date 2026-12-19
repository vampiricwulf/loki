// Package dbqueue opens an SQLite database whose writes take turns in the
// order they asked.
//
// SQLite allows one writer at a time, and the others sleep and look again
// until the lock happens to be free. Nothing makes that fair: with several jobs
// saving at once, one can lose for seconds. Here a write waits in a queue
// before it asks SQLite for the lock. Other programs using the same file aren't
// in the queue; busy_timeout still covers those.
package dbqueue

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"sync"
	"time"
)

// maxWait is how long a write waits for its turn before it goes to SQLite
// without one. Code that writes outside the transaction it holds is waiting for
// itself; this makes it fail with "database is locked", as it would without the
// queue, instead of hanging.
var maxWait = 5 * time.Second

// Open is sql.Open for the "sqlite" driver, with one queue for the returned
// database.
func Open(dsn string) (*sql.DB, error) {
	plain, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer plain.Close()
	return sql.OpenDB(&connector{drv: plain.Driver(), dsn: dsn, q: &queue{}}), nil
}

type queue struct {
	mu      sync.Mutex
	busy    bool
	waiting []chan struct{}
}

// take waits for a turn. The returned function ends it, and does nothing when
// the wait ran out before a turn came.
func (q *queue) take(ctx context.Context) (done func(), err error) {
	q.mu.Lock()
	if !q.busy {
		q.busy = true
		q.mu.Unlock()
		return q.next, nil
	}
	turn := make(chan struct{})
	q.waiting = append(q.waiting, turn)
	q.mu.Unlock()

	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case <-turn:
		return q.next, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-timer.C:
	}
	if !q.leave(turn) {
		// The turn came at the same moment.
		if err != nil {
			q.next()
			return nil, err
		}
		return q.next, nil
	}
	return func() {}, err
}

func (q *queue) next() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) == 0 {
		q.busy = false
		return
	}
	close(q.waiting[0])
	q.waiting = q.waiting[1:]
}

func (q *queue) leave(turn chan struct{}) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, w := range q.waiting {
		if w == turn {
			q.waiting = append(q.waiting[:i:i], q.waiting[i+1:]...)
			return true
		}
	}
	return false
}

type connector struct {
	drv driver.Driver
	dsn string
	q   *queue
}

func (c *connector) Driver() driver.Driver { return c.drv }

func (c *connector) Connect(context.Context) (driver.Conn, error) {
	inner, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &conn{sqliteConn: inner.(sqliteConn), q: c.q}, nil
}

// sqliteConn is what database/sql uses of the driver's connection. Reads go
// straight through; a write through Query (INSERT … RETURNING) does too, and
// relies on busy_timeout alone.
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

type conn struct {
	sqliteConn
	q    *queue
	inTx bool
}

func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	done := func() {}
	if !opts.ReadOnly {
		var err error
		if done, err = c.q.take(ctx); err != nil {
			return nil, err
		}
	}
	inner, err := c.sqliteConn.BeginTx(ctx, opts)
	if err != nil {
		done()
		return nil, err
	}
	c.inTx = true
	return &tx{Tx: inner, c: c, done: done}, nil
}

// turn is take for one statement: nothing to wait for inside a transaction,
// which has its turn, or for a statement that doesn't write.
func (c *conn) turn(ctx context.Context, query string) (func(), error) {
	if c.inTx || !writes(query) {
		return func() {}, nil
	}
	return c.q.take(ctx)
}

func writes(query string) bool {
	query = strings.TrimSpace(query)
	for _, read := range []string{"PRAGMA", "SELECT"} {
		if len(query) >= len(read) && strings.EqualFold(query[:len(read)], read) {
			return false
		}
	}
	return true
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	done, err := c.turn(ctx, query)
	if err != nil {
		return nil, err
	}
	defer done()
	return c.sqliteConn.ExecContext(ctx, query, args)
}

func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	inner, err := c.sqliteConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &stmt{sqliteStmt: inner.(sqliteStmt), c: c, query: query}, nil
}

type sqliteStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type stmt struct {
	sqliteStmt
	c     *conn
	query string
}

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	done, err := s.c.turn(ctx, s.query)
	if err != nil {
		return nil, err
	}
	defer done()
	return s.sqliteStmt.ExecContext(ctx, args)
}

type tx struct {
	driver.Tx
	c    *conn
	done func()
}

func (t *tx) end() {
	t.c.inTx = false
	t.done()
	t.done = func() {}
}

func (t *tx) Commit() error {
	defer t.end()
	return t.Tx.Commit()
}

func (t *tx) Rollback() error {
	defer t.end()
	return t.Tx.Rollback()
}
