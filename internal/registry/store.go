// Package registry stores create-only operations in a private local database.
package registry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

type failure string

func (f failure) Error() string { return string(f) }

const (
	ErrChanged   failure = "dependency revision changed"
	ErrDuplicate failure = "duplicate candidate"
	ErrExhausted failure = "attempt limit reached"
	ErrDenied    failure = "access denied"
	ErrConflict  failure = "intent or scope conflict"
	ErrBusy      failure = "already leased"
	ErrStale     failure = "lease expired or replaced"
	ErrInvalid   failure = "invalid operation"
)

// Intent fields are immutable. Input is a canonical string supplied by the host.
type Intent struct{ World, Kind, Key, Scope, Rules, Scenario, Schema, Input string }
type Receipt struct {
	World, Kind, Key, Scope string
	Revision                int64
}
type Claim struct {
	RetryAt, LeaseEnd time.Time
	Reason, Stop      string
	Value             string
	Attempts          int64
	Active            bool
	Token             int64
	Receipt           Receipt
}
type Store struct {
	db    *sql.DB
	allow func(context.Context, Intent) bool
	now   func() time.Time
}

const schema = `
CREATE TABLE operations (
 world TEXT NOT NULL, kind TEXT NOT NULL, op TEXT NOT NULL,
 scope TEXT NOT NULL, digest BLOB NOT NULL,
 token INTEGER NOT NULL CHECK(token>0), expires INTEGER NOT NULL,
 PRIMARY KEY(world,kind,op), UNIQUE(world,scope)
);
CREATE TABLE facts (
 revision INTEGER PRIMARY KEY, world TEXT NOT NULL, kind TEXT NOT NULL,
 op TEXT NOT NULL, value TEXT NOT NULL, provenance TEXT NOT NULL,
 UNIQUE(world,kind,op),
 FOREIGN KEY(world,kind,op) REFERENCES operations(world,kind,op)
);
PRAGMA user_version=1;`

// Open requires a dedicated file in an application-controlled directory.
func Open(ctx context.Context, path string, allow func(context.Context, Intent) bool) (*Store, error) {
	if allow == nil || !filepath.IsAbs(path) {
		return nil, ErrInvalid
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	name := filepath.ToSlash(path)
	if name[0] != '/' {
		name = "/" + name
	}
	u := url.URL{Scheme: "file", Path: name, RawQuery: "_txlock=immediate&_pragma=busy_timeout(3000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db, allow, time.Now}
	if err = s.init(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) init(ctx context.Context) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	var v int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	switch v {
	case 0:
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return ErrInvalid
		}
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		fallthrough
	case 1:
		if _, err = tx.ExecContext(ctx, schemaV2); err != nil {
			return err
		}
		fallthrough
	case 2:
		if _, err = tx.ExecContext(ctx, schemaV3); err != nil {
			return err
		}
		fallthrough
	case 3:
		if _, err = tx.ExecContext(ctx, schemaV4); err != nil {
			return err
		}
	case 4:
	default:
		return fmt.Errorf("unsupported registry version %d", v)
	}
	return tx.Commit()
}

func (s *Store) Acquire(ctx context.Context, i Intent, ttl time.Duration) (Claim, error) {
	if ttl <= 0 {
		return Claim{}, ErrInvalid
	}
	return s.apply(ctx, i, operation{ttl: ttl})
}

// Commit accepts only validated data from the trusted dispatcher.
func (s *Store) Commit(ctx context.Context, i Intent, token int64, value, provenance string) (Receipt, error) {
	if token <= 0 || value == "" || provenance == "" {
		return Receipt{}, ErrInvalid
	}
	c, err := s.apply(ctx, i, operation{token: token, value: value, provenance: provenance})
	return c.Receipt, err
}

type Read struct {
	Source   Intent
	Revision int64
}

type operation struct {
	keys                          []UniqueKey
	policy                        RetryPolicy
	permanent                     bool
	reads                         []Read
	ttl                           time.Duration
	token, limit                  int64
	value, provenance, reason     string
	read, release, unique, direct bool
}

func (s *Store) Inspect(ctx context.Context, i Intent) (Claim, error) {
	return s.apply(ctx, i, operation{read: true})
}

func (s *Store) RegisterPlan(ctx context.Context, i Intent, value string) (Claim, error) {
	if value == "" {
		return Claim{}, ErrInvalid
	}
	return s.apply(ctx, i, operation{direct: true, value: value, provenance: "plan/v1"})
}

func (s *Store) Lease(ctx context.Context, i Intent, ttl time.Duration, limit int, reads ...Read) (Claim, error) {
	return s.LeaseWithPolicy(ctx, i, ttl, limit, RetryPolicy{}, reads...)
}

func (s *Store) Release(ctx context.Context, i Intent, token int64, reason string, limit int) error {
	return s.ReleaseWithPolicy(ctx, i, token, reason, limit, RetryPolicy{}, false)
}

// CommitUnique enforces value uniqueness within a world and operation kind.
func (s *Store) CommitUnique(ctx context.Context, i Intent, token int64, value, provenance string, reads ...Read) (Claim, error) {
	if token <= 0 || value == "" || provenance == "" {
		return Claim{}, ErrInvalid
	}
	return s.apply(ctx, i, operation{reads: reads, token: token, value: value, provenance: provenance, unique: true})
}

func (s *Store) Check(ctx context.Context, i Intent) error {
	if !s.allow(ctx, i) {
		return ErrDenied
	}
	for _, v := range i.fields() {
		if v == "" || !utf8.ValidString(v) {
			return ErrInvalid
		}
	}
	return nil
}
func (i Intent) fields() []string {
	return []string{i.World, i.Kind, i.Key, i.Scope, i.Rules, i.Scenario, i.Schema, i.Input}
}

func (s *Store) apply(ctx context.Context, i Intent, op operation) (claim Claim, err error) {
	if err = s.Check(ctx, i); err != nil {
		return Claim{}, err
	}
	data := []byte("intent/v1:")
	for _, v := range i.fields() {
		data = binary.AppendUvarint(data, uint64(len(v)))
		data = append(data, v...)
	}
	digest := sha256.Sum256(data)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Claim{}, err
	}
	defer rollback(tx, &err)
	var c Claim
	var stored []byte
	var current, expires, revision, deadline, retryAt, failures int64
	err = tx.QueryRowContext(ctx, `SELECT digest,token,expires,deadline,retry_at,failures,coalesce(revision,0),coalesce(value,'')
 FROM operations LEFT JOIN facts USING(world,kind,op)
 WHERE world=? AND kind=? AND op=?`, i.World, i.Kind, i.Key).Scan(&stored, &current, &expires, &deadline, &retryAt, &failures, &revision, &c.Value)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return Claim{}, err
	}
	if !missing && string(stored) != string(digest[:]) {
		return Claim{}, ErrConflict
	}
	if revision == 0 {
		if err = s.checkReads(ctx, tx, i, op.reads); err != nil {
			return Claim{}, err
		}
	}
	now := s.now().UnixNano()
	c.Attempts = current
	c.Active = !missing && revision == 0 && expires > now
	if revision == 0 {
		err = tx.QueryRowContext(ctx, `SELECT coalesce(max(CASE WHEN token=0 THEN reason END),''),coalesce(max(CASE WHEN token=? AND token>0 THEN reason END),'') FROM outcomes WHERE world=? AND kind=? AND op=? AND token IN (0,?)`, current, i.World, i.Kind, i.Key, current).Scan(&c.Stop, &c.Reason)
		if err != nil {
			return Claim{}, err
		}
		if c.Stop != "" {
			c.Active = false
			if !op.read {
				if c.Stop == "cancelled" {
					return Claim{}, ErrCancelled
				}
				return Claim{}, ErrBlocked
			}
		} else if current > 0 && !c.Active && expires != 0 && c.Reason == "" {
			c.Reason = "expired"
			if err = record(ctx, tx, i, current, c.Reason); err != nil {
				return Claim{}, err
			}
		}
	}
	if revision == 0 && c.Stop == "" && deadline != 0 && now >= deadline && (op.read || op.ttl > 0) {
		c.Stop = "expired"
		if err = record(ctx, tx, i, 0, c.Stop); err != nil {
			return Claim{}, err
		}
	}
	// A second dispatcher can observe the timeout before the old worker returns.
	if op.ttl > 0 && op.policy.Valid() && deadline > now && revision == 0 && c.Stop == "" && expires != 0 && !c.Active && current < op.limit {
		retryAt = expires + min(int64(op.policy.delay(failures)), deadline-expires)
		if _, err = tx.ExecContext(ctx, "UPDATE operations SET expires=0,retry_at=?,failures=failures+1 WHERE world=? AND kind=? AND op=?", retryAt, i.World, i.Kind, i.Key); err != nil {
			return Claim{}, err
		}
	}
	if retryAt > now && c.Stop == "" {
		c.RetryAt = time.Unix(0, retryAt)
	}
	switch {
	case revision != 0:
	// Replay returns the canonical value even when an old worker arrives late.
	case op.read || c.Stop != "" || op.ttl > 0 && retryAt > now:
		err = nil
	case op.direct || op.token != 0:
		if op.direct {
			if !missing {
				return Claim{}, ErrConflict
			}
			if op.limit > 0 {
				var n int64
				if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM operations WHERE world=? AND kind=?", i.World, i.Kind).Scan(&n); err != nil {
					return Claim{}, err
				}
				if n >= op.limit {
					return Claim{}, ErrDecisionLimit
				}
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO operations(world,kind,op,scope,digest,token,expires) VALUES(?,?,?,?,?,1,0)", i.World, i.Kind, i.Key, i.Scope, digest[:]); err != nil {
				return Claim{}, err
			}
		} else if missing || op.token != current || !op.release && !c.Active {
			return Claim{}, ErrStale
		}
		if op.release {
			if expires == 0 && deadline != 0 {
				return Claim{}, ErrStale
			}
			if c.Reason != "" {
				op.reason = c.Reason
			}
			if op.permanent || op.limit > 0 && current >= op.limit {
				if err = record(ctx, tx, i, 0, op.reason); err != nil {
					return Claim{}, err
				}
			}
			if err = record(ctx, tx, i, current, op.reason); err != nil {
				return Claim{}, err
			}
			retryAt = 0
			if deadline != 0 && op.policy.Valid() && !op.permanent && current < op.limit && (op.reason == "provider" || op.reason == "expired") && now < deadline {
				retryAt = now + min(int64(op.policy.delay(failures)), deadline-now)
				failures++
			}
			_, err = tx.ExecContext(ctx, "UPDATE operations SET expires=0,retry_at=?,failures=? WHERE world=? AND kind=? AND op=?", retryAt, failures, i.World, i.Kind, i.Key)
			break
		}
		if op.unique {
			var exists bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM facts WHERE world=? AND kind=? AND value=?)", i.World, i.Kind, op.value).Scan(&exists); err != nil {
				return Claim{}, err
			}
			if exists {
				return Claim{}, ErrDuplicate
			}
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO facts(world,kind,op,value,provenance)
 VALUES(?,?,?,?,?) RETURNING revision`, i.World, i.Kind, i.Key, op.value, op.provenance).Scan(&revision)
		if err == nil && len(op.keys) > 0 {
			err = insertKeys(ctx, tx, i.World, revision, op.keys)
		}
		if err == nil && !op.direct {
			err = record(ctx, tx, i, current, "committed")
		}
		c.Value = op.value
		c.Active = false
	case c.Active:
		return Claim{}, ErrBusy
	case op.limit > 0 && current >= op.limit:
		return Claim{}, ErrExhausted
	default:
		if missing && op.policy.Valid() {
			deadline = now + int64(op.policy.MaxElapsed)
			if deadline <= now {
				return Claim{}, ErrInvalid
			}
		}
		if deadline != 0 {
			op.ttl = min(op.ttl, time.Duration(deadline-now))
		}
		end := now + int64(op.ttl)
		if end <= now {
			return Claim{}, ErrInvalid
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO operations(world,kind,op,scope,digest,token,expires,deadline)
 VALUES(?,?,?,?,?,1,?,?) ON CONFLICT(world,kind,op) DO UPDATE SET token=token+1,expires=excluded.expires,retry_at=0
 ON CONFLICT(world,scope) DO NOTHING RETURNING token`, i.World, i.Kind, i.Key, i.Scope, digest[:], end, deadline).Scan(&c.Token)
		c.LeaseEnd = time.Unix(0, end)
		c.Attempts, c.Active = c.Token, true
		if errors.Is(err, sql.ErrNoRows) {
			return Claim{}, ErrConflict
		}
	}
	if err != nil {
		return Claim{}, err
	}
	if revision != 0 {
		c.Receipt = Receipt{i.World, i.Kind, i.Key, i.Scope, revision}
	}
	if err = tx.Commit(); err != nil {
		return Claim{}, err
	}
	return c, nil
}

func rollback(tx *sql.Tx, cause *error) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		*cause = errors.Join(*cause, err)
	}
}

func (s *Store) checkReads(ctx context.Context, tx *sql.Tx, i Intent, reads []Read) error {
	if len(reads) > 0 {
		if err := s.Check(ctx, i); err != nil {
			return err
		}
	}
	for _, read := range reads {
		src := read.Source
		if src.World != i.World || read.Revision <= 0 {
			return ErrInvalid
		}
		if src.Kind != i.Kind {
			run, ok := strings.CutPrefix(i.Kind, "task/v1/")
			if !ok || src.Kind != DecisionPrefix+run {
				return ErrInvalid
			}
			if err := s.CheckCouncil(ctx, i.World, run); err != nil {
				return err
			}
		} else if err := s.Check(ctx, src); err != nil {
			return err
		}
		var rev int64
		err := tx.QueryRowContext(ctx, "SELECT revision FROM facts WHERE world=? AND kind=? AND op=?", src.World, src.Kind, src.Key).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) || err == nil && rev != read.Revision {
			return ErrChanged
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Snapshot reads the visible subset selected by the trusted dispatcher.
func (s *Store) Snapshot(ctx context.Context, target Intent, sources []Intent, decisionID string) (facts map[string]string, reads []Read, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer rollback(tx, &err)
	if err = s.Check(ctx, target); err != nil {
		return nil, nil, err
	}
	facts = make(map[string]string, len(sources))
	for _, src := range sources {
		if src.World != target.World || src.Kind != target.Kind {
			return nil, nil, ErrInvalid
		}
		if err = s.Check(ctx, src); err != nil {
			return nil, nil, err
		}
		var value string
		var rev int64
		err = tx.QueryRowContext(ctx, "SELECT value,revision FROM facts WHERE world=? AND kind=? AND op=?", src.World, src.Kind, src.Key).Scan(&value, &rev)
		if err != nil {
			return nil, nil, err
		}
		facts[src.Key] = value
		reads = append(reads, Read{src, rev})
	}
	if decisionID != "" {
		run, ok := strings.CutPrefix(target.Kind, "task/v1/")
		if !ok {
			return nil, nil, ErrInvalid
		}
		if err = s.CheckCouncil(ctx, target.World, run); err != nil {
			return nil, nil, err
		}
		src := Intent{World: target.World, Kind: DecisionPrefix + run, Key: decisionID}
		var rev int64
		err = tx.QueryRowContext(ctx, "SELECT revision FROM facts WHERE world=? AND kind=? AND op=?", src.World, src.Kind, src.Key).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrDecisionMissing
		}
		if err != nil {
			return nil, nil, err
		}
		reads = append(reads, Read{src, rev})
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	return facts, reads, nil
}

// Provenance reads only committed metadata without changing attempt state.
func (s *Store) Provenance(ctx context.Context, i Intent) (string, int64, error) {
	if err := s.Check(ctx, i); err != nil {
		return "", 0, err
	}
	var raw string
	var rev int64
	err := s.db.QueryRowContext(ctx, "SELECT provenance,revision FROM facts WHERE world=? AND kind=? AND op=?", i.World, i.Kind, i.Key).Scan(&raw, &rev)
	return raw, rev, err
}
