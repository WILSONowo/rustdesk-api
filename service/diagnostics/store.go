package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Keep the high-churn, optional diagnostics store off the accounts database.
// Never log SQL parameters or request bodies. One store is used per instance.
const (
	RawTTL        = 14 * 24 * time.Hour
	AggregateDays = 90
	DailyLimit    = 10000 // new endpoint snapshots, not cumulative samples
	schemaVersion = 1
)

var (
	ErrCapacity = errors.New("daily diagnostic budget exhausted")
	ErrBusy     = errors.New("busy")
	ErrConflict = errors.New("conflicting snapshot")
	zone        = time.FixedZone("UTC+8", 8*3600)
)

type Store struct {
	db      *sql.DB
	write   sync.Mutex
	readers chan struct{}
	cacheMu sync.Mutex
	cache   map[Filter]cached
}
type cached struct {
	until   int64
	summary *Overview
}

func Open(directory string) (*Store, error) {
	dir, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrInvalid
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "sessions.sqlite")
	if file, e := os.Lstat(path); e == nil && (!file.Mode().IsRegular() || file.Mode()&os.ModeSymlink != 0) {
		return nil, ErrInvalid
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	db, err := sql.Open("sqlite3", uri.String()+"?_journal_mode=WAL&_busy_timeout=500&_secure_delete=on&_synchronous=NORMAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	closeOnError := true
	defer func() {
		if closeOnError {
			db.Close()
		}
	}()
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if version > schemaVersion {
		return nil, fmt.Errorf("diagnostics database version %d is newer than %d", version, schemaVersion)
	}
	if _, err = db.Exec(`BEGIN IMMEDIATE;
 CREATE TABLE IF NOT EXISTS sessions (
   id INTEGER PRIMARY KEY AUTOINCREMENT,
   trace TEXT NOT NULL, role TEXT NOT NULL,
   first_at INTEGER NOT NULL, updated INTEGER NOT NULL, day TEXT NOT NULL,
   platform TEXT NOT NULL, version TEXT NOT NULL, state TEXT NOT NULL,
   initial TEXT NOT NULL, route TEXT NOT NULL, issue TEXT NOT NULL, seq INTEGER NOT NULL,
   report BLOB NOT NULL,
   UNIQUE(trace,role)
 );
 CREATE INDEX IF NOT EXISTS diag_time ON sessions(first_at);
 CREATE INDEX IF NOT EXISTS diag_day ON sessions(day,role);
 CREATE INDEX IF NOT EXISTS diag_route ON sessions(route,id);
 CREATE INDEX IF NOT EXISTS diag_issue ON sessions(issue,id);
 CREATE TABLE IF NOT EXISTS quality_windows(
   trace TEXT NOT NULL,role TEXT NOT NULL,ms INTEGER NOT NULL,updated INTEGER NOT NULL,payload BLOB NOT NULL,
   PRIMARY KEY(trace,role,ms)
 );
 CREATE INDEX IF NOT EXISTS quality_expiry ON quality_windows(updated);
 CREATE TABLE IF NOT EXISTS aggregates(
   day TEXT NOT NULL, platform TEXT NOT NULL, version TEXT NOT NULL, payload BLOB NOT NULL,
   PRIMARY KEY(day,platform,version)
 );
 PRAGMA user_version=1;
 COMMIT;`); err != nil {
		return nil, err
	}
	closeOnError = false
	return &Store{db: db, readers: make(chan struct{}, 2), cache: make(map[Filter]cached)}, nil
}
func (s *Store) Close() error     { return s.db.Close() }
func dayKey(now time.Time) string { return now.In(zone).Format("2006-01-02") }
func dayStart(now time.Time, days int) time.Time {
	t := now.In(zone)
	return time.Date(t.Year(), t.Month(), t.Day()-days+1, 0, 0, 0, 0, zone)
}

// Store the latest cumulative snapshot. Terminal records cannot be reopened,
// and duplicate/out-of-order retries never increment the aggregate totals.
func (s *Store) Save(ctx context.Context, r Report, now time.Time) error {
	if !r.valid() {
		return ErrInvalid
	}
	var windows []Window
	if r.Detail != nil {
		d := *r.Detail
		windows = d.Windows
		d.Windows = []Window{}
		r.Detail = &d
	}
	data, err := json.Marshal(r)
	if err != nil || len(data) > MaxBody {
		return ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var prev []byte
	err = tx.QueryRowContext(ctx, "SELECT id,report FROM sessions WHERE trace=? AND role=?", r.Trace, r.Role).Scan(&id, &prev)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var count int
		key := dayKey(now)
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sessions WHERE day=?", key).Scan(&count); err != nil {
			return err
		}
		if count >= DailyLimit {
			return ErrCapacity
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO sessions(trace,role,first_at,updated,day,platform,version,state,initial,route,issue,seq,report)
     VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.Trace, r.Role, now.Unix(), now.Unix(), key, r.OS, r.Version, r.State, r.Initial, r.Route, r.Issue, r.Seq, data)
	case err == nil:
		var old Report
		if err = json.Unmarshal(prev, &old); err != nil {
			return err
		}
		if r.Seq <= old.Seq || oneOf(old.State, "ended", "failed") {
			return nil
		}
		if old.Version != r.Version || old.OS != r.OS || old.Arch != r.Arch || r.Duration < old.Duration ||
			old.Stages.Login != nil && (r.Stages.Login == nil || *old.Stages.Login != *r.Stages.Login) ||
			r.Samples < old.Samples || r.Switches < old.Switches || r.Fallbacks < old.Fallbacks || old.Initial != "unknown" && r.Initial != old.Initial {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, "UPDATE sessions SET updated=?,state=?,initial=?,route=?,issue=?,seq=?,report=? WHERE id=?",
			now.Unix(), r.State, r.Initial, r.Route, r.Issue, r.Seq, data, id)
	}
	if err != nil {
		return err
	}
	for _, w := range windows {
		payload, e := json.Marshal(w)
		if e != nil {
			return e
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO quality_windows(trace,role,ms,updated,payload) VALUES(?,?,?,?,?)", r.Trace, r.Role, w.MS, now.Unix(), payload); err != nil {
			return err
		}
	}
	if len(windows) > 0 {
		if _, err = tx.ExecContext(ctx, "DELETE FROM quality_windows WHERE trace=? AND role=? AND ms < (SELECT ms FROM quality_windows WHERE trace=? AND role=? ORDER BY ms DESC LIMIT 1 OFFSET 359)", r.Trace, r.Role, r.Trace, r.Role); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type bucketKey struct{ Day, OS, Version string }

func (s *Store) pruneBatch(ctx context.Context, now time.Time) (int, error) {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM quality_windows WHERE updated<=?", now.Add(-72*time.Hour).Unix()); err != nil {
		return 0, err
	}
	cutoff := dayKey(dayStart(now, AggregateDays))
	if _, err = tx.ExecContext(ctx, "DELETE FROM aggregates WHERE day<?", cutoff); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,day,report FROM sessions WHERE first_at<=? ORDER BY first_at,id LIMIT 256", now.Add(-RawTTL).Unix())
	if err != nil {
		return 0, err
	}
	ids := make([]int64, 0, 256)
	groups := map[bucketKey]*cube{}
	for rows.Next() {
		var id int64
		var key string
		var data []byte
		if err = rows.Scan(&id, &key, &data); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		if key < cutoff {
			continue
		}
		var r Report
		if err = json.Unmarshal(data, &r); err != nil {
			rows.Close()
			return 0, err
		}
		k := bucketKey{key, r.OS, r.Version}
		if groups[k] == nil {
			groups[k] = newCube()
		}
		groups[k].add(&r)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, err
	}
	for k, v := range groups {
		var old []byte
		err = tx.QueryRowContext(ctx, "SELECT payload FROM aggregates WHERE day=? AND platform=? AND version=?", k.Day, k.OS, k.Version).Scan(&old)
		if err == nil {
			var prior cube
			if err = json.Unmarshal(old, &prior); err != nil {
				return 0, err
			}
			v.merge(&prior)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		summary, e := json.Marshal(v)
		if e != nil {
			return 0, e
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO aggregates(day,platform,version,payload) VALUES(?,?,?,?)", k.Day, k.OS, k.Version, summary); err != nil {
			return 0, err
		}
	}
	for _, id := range ids {
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE id=?", id); err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit()
}

// Remove detailed rows in the very same transaction as their ID-free rollup.
// A crash can neither duplicate measurements nor silently skip expiry.
func (s *Store) Prune(ctx context.Context, now time.Time) error {
	deleted := 0
	for {
		n, err := s.pruneBatch(ctx, now)
		if err != nil {
			return err
		}
		deleted += n
		if n < 256 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if deleted != 0 {
		s.cacheMu.Lock()
		clear(s.cache)
		s.cacheMu.Unlock()
		_, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
		return err
	}
	return nil
}

func (s *Store) Maintain(ctx context.Context, failed func()) {
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	for {
		if s.Prune(ctx, time.Now()) != nil && ctx.Err() == nil {
			failed()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
