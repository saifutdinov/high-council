package registry

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"
)

const schemaV4 = `
CREATE TABLE unique_keys(
 world TEXT NOT NULL, namespace TEXT NOT NULL, value TEXT NOT NULL,
 revision INTEGER NOT NULL REFERENCES facts(revision),
 PRIMARY KEY(world,namespace,value)
) WITHOUT ROWID;
PRAGMA user_version=4;`

type UniqueKey struct{ Namespace, Value string }

func ValidKeys(keys []UniqueKey) bool {
	if len(keys) == 0 || len(keys) > 16 {
		return false
	}
	seen := make(map[UniqueKey]bool, len(keys))
	for _, key := range keys {
		if seen[key] {
			return false
		}
		seen[key] = true
		for _, s := range []string{key.Namespace, key.Value} {
			if len(s) > 1024 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
				return false
			}
		}
	}
	return true
}

func (s *Store) CommitKeys(ctx context.Context, i Intent, token int64, value, provenance string, keys []UniqueKey, reads ...Read) (Claim, error) {
	if token <= 0 || value == "" || provenance == "" || !ValidKeys(keys) {
		return Claim{}, ErrInvalid
	}
	return s.apply(ctx, i, operation{keys: keys, reads: reads, token: token, value: value, provenance: provenance})
}

func insertKeys(ctx context.Context, tx *sql.Tx, world string, revision int64, keys []UniqueKey) error {
	for _, key := range keys {
		res, err := tx.ExecContext(ctx, `INSERT INTO unique_keys(world,namespace,value,revision) VALUES(?,?,?,?)
 ON CONFLICT(world,namespace,value) DO NOTHING`, world, key.Namespace, key.Value, revision)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrDuplicate
		}
	}
	return nil
}
