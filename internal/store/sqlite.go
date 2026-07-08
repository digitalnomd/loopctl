package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned by Get* methods when the requested row does not exist.
var ErrNotFound = errors.New("store: not found")

const timeLayout = time.RFC3339Nano

type sqliteStore struct {
	db *sql.DB
}

// Open opens (creating if necessary) a SQLite database at path and applies
// migrations. path may be ":memory:" for an ephemeral in-process database
// (used by tests).
func Open(path string) (Store, error) {
	dsn := path
	if path != ":memory:" {
		dir := filepath.Dir(path)
		if dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("store: create db dir: %w", err)
			}
		}
		dsn = fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", path)
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}

	// modernc.org/sqlite does not support concurrent writer connections
	// well; serialize all access through a single connection. WAL mode
	// still allows readers to proceed while a write transaction is
	// in-flight in-process because everything funnels through the same
	// *sql.DB, and busy_timeout covers any external `sqlite3` inspection.
	db.SetMaxOpenConns(1)

	if path == ":memory:" {
		if _, err := db.Exec("PRAGMA busy_timeout=5000;"); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: pragma busy_timeout: %w", err)
		}
		// WAL is meaningless for :memory: (and unsupported by some
		// builds), so only foreign keys is set here.
		if _, err := db.Exec("PRAGMA foreign_keys=ON;"); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: pragma foreign_keys: %w", err)
		}
	}

	if _, err := db.ExecContext(context.Background(), schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}

	return &sqliteStore{db: db}, nil
}

func (s *sqliteStore) Close() error {
	return s.db.Close()
}

// ---- Loops ----

func (s *sqliteStore) UpsertLoop(ctx context.Context, l Loop) error {
	now := time.Now().UTC().Format(timeLayout)
	createdAt := l.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	if l.State == "" {
		l.State = LoopStateIdle
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO loops (id, name, kind, config_json, interval_secs, state, paused, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			kind=excluded.kind,
			config_json=excluded.config_json,
			interval_secs=excluded.interval_secs,
			state=excluded.state,
			paused=excluded.paused,
			updated_at=excluded.updated_at
	`, l.ID, l.Name, l.Kind, l.ConfigJSON, l.IntervalSecs, l.State, boolToInt(l.Paused),
		createdAt.UTC().Format(timeLayout), now)
	if err != nil {
		return fmt.Errorf("store: upsert loop: %w", err)
	}
	return nil
}

func (s *sqliteStore) GetLoop(ctx context.Context, id string) (Loop, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, kind, config_json, interval_secs, state, paused, created_at, updated_at
		FROM loops WHERE id = ?`, id)
	var l Loop
	var paused int
	var createdAt, updatedAt string
	if err := row.Scan(&l.ID, &l.Name, &l.Kind, &l.ConfigJSON, &l.IntervalSecs, &l.State, &paused, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Loop{}, ErrNotFound
		}
		return Loop{}, fmt.Errorf("store: get loop: %w", err)
	}
	l.Paused = paused != 0
	l.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	l.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return l, nil
}

func (s *sqliteStore) ListLoops(ctx context.Context) ([]LoopSummary, error) {
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(timeLayout)
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			l.id, l.name, l.kind, l.config_json, l.interval_secs, l.state, l.paused, l.created_at, l.updated_at,
			lastrun.started_at, lastrun.status,
			COALESCE(r24.cnt, 0), COALESCE(r24.cost, 0),
			COALESCE(rt.cnt, 0), COALESCE(rt.cost, 0)
		FROM loops l
		LEFT JOIN (
			SELECT r.loop_id, r.started_at, r.status
			FROM runs r
			INNER JOIN (
				SELECT loop_id, MAX(started_at) AS max_started
				FROM runs
				WHERE started_at IS NOT NULL
				GROUP BY loop_id
			) m ON m.loop_id = r.loop_id AND m.max_started = r.started_at
		) lastrun ON lastrun.loop_id = l.id
		LEFT JOIN (
			SELECT loop_id, COUNT(*) AS cnt, SUM(cost_usd) AS cost
			FROM runs
			WHERE started_at >= ?
			GROUP BY loop_id
		) r24 ON r24.loop_id = l.id
		LEFT JOIN (
			SELECT loop_id, COUNT(*) AS cnt, SUM(cost_usd) AS cost
			FROM runs
			GROUP BY loop_id
		) rt ON rt.loop_id = l.id
		ORDER BY l.name ASC
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("store: list loops: %w", err)
	}
	defer rows.Close()

	var out []LoopSummary
	for rows.Next() {
		var ls LoopSummary
		var paused int
		var createdAt, updatedAt string
		var lastRunAt, lastRunStatus sql.NullString
		if err := rows.Scan(
			&ls.ID, &ls.Name, &ls.Kind, &ls.ConfigJSON, &ls.IntervalSecs, &ls.State, &paused, &createdAt, &updatedAt,
			&lastRunAt, &lastRunStatus,
			&ls.RunsLast24h, &ls.CostLast24hUSD,
			&ls.TotalRuns, &ls.TotalCostUSD,
		); err != nil {
			return nil, fmt.Errorf("store: scan loop summary: %w", err)
		}
		ls.Paused = paused != 0
		ls.CreatedAt, _ = time.Parse(timeLayout, createdAt)
		ls.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
		if lastRunAt.Valid {
			t, _ := time.Parse(timeLayout, lastRunAt.String)
			ls.LastRunAt = &t
		}
		ls.LastRunStatus = lastRunStatus.String
		out = append(out, ls)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *sqliteStore) SetLoopState(ctx context.Context, id, state string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE loops SET state=?, updated_at=? WHERE id=?`,
		state, time.Now().UTC().Format(timeLayout), id)
	if err != nil {
		return fmt.Errorf("store: set loop state: %w", err)
	}
	return checkRowsAffected(res)
}

func (s *sqliteStore) SetLoopPaused(ctx context.Context, id string, paused bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE loops SET paused=?, updated_at=? WHERE id=?`,
		boolToInt(paused), time.Now().UTC().Format(timeLayout), id)
	if err != nil {
		return fmt.Errorf("store: set loop paused: %w", err)
	}
	return checkRowsAffected(res)
}

// ---- Runs ----

func (s *sqliteStore) CreateRun(ctx context.Context, r Run) error {
	var startedAt, finishedAt sql.NullString
	if r.StartedAt != nil {
		startedAt = sql.NullString{String: r.StartedAt.UTC().Format(timeLayout), Valid: true}
	}
	if r.FinishedAt != nil {
		finishedAt = sql.NullString{String: r.FinishedAt.UTC().Format(timeLayout), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO runs (id, loop_id, trigger, status, started_at, finished_at, cost_usd, duration_ms, summary, error, workdir)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.LoopID, r.Trigger, r.Status, startedAt, finishedAt, r.CostUSD, r.DurationMS, r.Summary, r.Error, r.Workdir)
	if err != nil {
		return fmt.Errorf("store: create run: %w", err)
	}
	return nil
}

func (s *sqliteStore) UpdateRunStatus(ctx context.Context, runID, status, summary, errMsg string, costUSD float64, durationMS int64) error {
	now := time.Now().UTC().Format(timeLayout)
	res, err := s.db.ExecContext(ctx, `
		UPDATE runs SET
			status=?,
			summary=?,
			error=?,
			cost_usd=?,
			duration_ms=?,
			finished_at=COALESCE(finished_at, ?)
		WHERE id=?
	`, status, summary, errMsg, costUSD, durationMS, now, runID)
	if err != nil {
		return fmt.Errorf("store: update run status: %w", err)
	}
	return checkRowsAffected(res)
}

func (s *sqliteStore) ListRuns(ctx context.Context, loopID string, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, loop_id, trigger, status, started_at, finished_at, cost_usd, duration_ms, summary, error, workdir
		FROM runs WHERE loop_id=? ORDER BY started_at DESC, id DESC LIMIT ?
	`, loopID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list runs: %w", err)
	}
	defer rows.Close()
	return scanRuns(rows)
}

func (s *sqliteStore) GetRun(ctx context.Context, runID string) (Run, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, loop_id, trigger, status, started_at, finished_at, cost_usd, duration_ms, summary, error, workdir
		FROM runs WHERE id=?
	`, runID)
	var r Run
	var startedAt, finishedAt sql.NullString
	if err := row.Scan(&r.ID, &r.LoopID, &r.Trigger, &r.Status, &startedAt, &finishedAt, &r.CostUSD, &r.DurationMS, &r.Summary, &r.Error, &r.Workdir); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Run{}, ErrNotFound
		}
		return Run{}, fmt.Errorf("store: get run: %w", err)
	}
	if startedAt.Valid {
		t, _ := time.Parse(timeLayout, startedAt.String)
		r.StartedAt = &t
	}
	if finishedAt.Valid {
		t, _ := time.Parse(timeLayout, finishedAt.String)
		r.FinishedAt = &t
	}
	return r, nil
}

func scanRuns(rows *sql.Rows) ([]Run, error) {
	var out []Run
	for rows.Next() {
		var r Run
		var startedAt, finishedAt sql.NullString
		if err := rows.Scan(&r.ID, &r.LoopID, &r.Trigger, &r.Status, &startedAt, &finishedAt, &r.CostUSD, &r.DurationMS, &r.Summary, &r.Error, &r.Workdir); err != nil {
			return nil, fmt.Errorf("store: scan run: %w", err)
		}
		if startedAt.Valid {
			t, _ := time.Parse(timeLayout, startedAt.String)
			r.StartedAt = &t
		}
		if finishedAt.Valid {
			t, _ := time.Parse(timeLayout, finishedAt.String)
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- Events ----

func (s *sqliteStore) AppendEvent(ctx context.Context, e Event) error {
	ts := e.TS
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO events (run_id, ts, kind, payload) VALUES (?, ?, ?, ?)
	`, e.RunID, ts.UTC().Format(timeLayout), e.Kind, e.Payload)
	if err != nil {
		return fmt.Errorf("store: append event: %w", err)
	}
	return nil
}

func (s *sqliteStore) ListEvents(ctx context.Context, runID string, afterID int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, run_id, ts, kind, payload FROM events
		WHERE run_id=? AND id > ? ORDER BY id ASC
	`, runID, afterID)
	if err != nil {
		return nil, fmt.Errorf("store: list events: %w", err)
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		var e Event
		var ts string
		if err := rows.Scan(&e.ID, &e.RunID, &ts, &e.Kind, &e.Payload); err != nil {
			return nil, fmt.Errorf("store: scan event: %w", err)
		}
		e.TS, _ = time.Parse(timeLayout, ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- Approvals ----

func (s *sqliteStore) CreateApproval(ctx context.Context, a Approval) error {
	createdAt := a.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	status := a.Status
	if status == "" {
		status = ApprovalPending
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO approvals (id, run_id, loop_id, created_at, kind, payload, status, resolved_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL)
	`, a.ID, a.RunID, a.LoopID, createdAt.UTC().Format(timeLayout), a.Kind, a.Payload, status)
	if err != nil {
		return fmt.Errorf("store: create approval: %w", err)
	}
	return nil
}

func (s *sqliteStore) ListPendingApprovals(ctx context.Context) ([]Approval, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, run_id, loop_id, created_at, kind, payload, status, resolved_at
		FROM approvals WHERE status='PENDING' ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list pending approvals: %w", err)
	}
	defer rows.Close()

	var out []Approval
	for rows.Next() {
		var a Approval
		var createdAt string
		var resolvedAt sql.NullString
		if err := rows.Scan(&a.ID, &a.RunID, &a.LoopID, &createdAt, &a.Kind, &a.Payload, &a.Status, &resolvedAt); err != nil {
			return nil, fmt.Errorf("store: scan approval: %w", err)
		}
		a.CreatedAt, _ = time.Parse(timeLayout, createdAt)
		if resolvedAt.Valid {
			t, _ := time.Parse(timeLayout, resolvedAt.String)
			a.ResolvedAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *sqliteStore) ResolveApproval(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE approvals SET status=?, resolved_at=? WHERE id=?
	`, status, time.Now().UTC().Format(timeLayout), id)
	if err != nil {
		return fmt.Errorf("store: resolve approval: %w", err)
	}
	return checkRowsAffected(res)
}

// ---- helpers ----

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func checkRowsAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return nil // driver doesn't support RowsAffected; not fatal
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
