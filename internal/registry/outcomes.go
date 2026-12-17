package registry

import (
	"context"
	"database/sql"
	"errors"
)

// Token zero records a terminal decision independent of any provider attempt.
const schemaV2 = `
CREATE TABLE outcomes (
 world TEXT NOT NULL, kind TEXT NOT NULL, op TEXT NOT NULL,
 token INTEGER NOT NULL CHECK(token>=0),
 reason TEXT NOT NULL CHECK(reason IN ('expired','provider','invalid','duplicate','cancelled','dependency','context','committed')),
 PRIMARY KEY(world,kind,op,token)
);
PRAGMA user_version=2;`

const ErrCancelled failure = "operation cancelled"
const ErrBlocked failure = "operation blocked"

func record(ctx context.Context, tx *sql.Tx, i Intent, token int64, reason string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO outcomes(world,kind,op,token,reason) VALUES(?,?,?,?,?)
 ON CONFLICT(world,kind,op,token) DO NOTHING`, i.World, i.Kind, i.Key, token, reason)
	return err
}

// Stop atomically fences all unfinished operations in the supplied set.
func (s *Store) Stop(ctx context.Context, items []Intent, reason string, reads ...Read) (err error) {
	if reason != "cancelled" && reason != "dependency" && reason != "context" {
		return ErrInvalid
	}
	for _, i := range items {
		if err = s.Check(ctx, i); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	for _, i := range items {
		var token, expires, revision int64
		err = tx.QueryRowContext(ctx, `SELECT token,expires,coalesce(revision,0) FROM operations LEFT JOIN facts USING(world,kind,op)
 WHERE world=? AND kind=? AND op=?`, i.World, i.Kind, i.Key).Scan(&token, &expires, &revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if revision != 0 {
			if reason == "context" {
				return ErrBusy
			}
			continue
		}
		if err = s.checkReads(ctx, tx, i, reads); err != nil {
			return err
		}
		if expires != 0 {
			active := expires > s.now().UnixNano()
			if active && reason != "cancelled" {
				return ErrBusy
			}
			outcome := "expired"
			if active {
				outcome = "cancelled"
			}
			if err = record(ctx, tx, i, token, outcome); err != nil {
				return err
			}
		}
		if err = record(ctx, tx, i, 0, reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// History returns completed attempt numbers and bounded outcomes, never raw errors.
func (s *Store) History(ctx context.Context, i Intent) (history map[int64]string, err error) {
	if err := s.Check(ctx, i); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT token,reason FROM outcomes WHERE world=? AND kind=? AND op=? AND token>0`, i.World, i.Kind, i.Key)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	results := make(map[int64]string)
	for rows.Next() {
		var token int64
		var reason string
		if err = rows.Scan(&token, &reason); err != nil {
			return nil, err
		}
		results[token] = reason
	}
	return results, rows.Err()
}
