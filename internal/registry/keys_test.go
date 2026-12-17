package registry

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAtomicKeys(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "keys.db")
	a, b := openTest(t, path), openTest(t, path)
	first := request()
	first.Kind = "task/v1/one"
	second := first
	second.Kind = "task/v1/two"
	second.Scope = "second"
	shared := UniqueKey{"names", "same"}
	free := UniqueKey{"numbers", "2"}
	for _, i := range []Intent{first, second} {
		if _, err := a.Lease(ctx, i, time.Minute, 2); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := a.CommitKeys(ctx, first, 1, "original", "proof", []UniqueKey{shared})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.CommitKeys(ctx, second, 1, "different", "proof", []UniqueKey{free, shared}); !errors.Is(err, ErrDuplicate) {
		t.Fatal(err)
	}
	c, err := a.Inspect(ctx, second)
	if err != nil || c.Receipt.Revision != 0 || !c.Active {
		t.Fatal(c, err)
	}
	h, err := a.History(ctx, second)
	if err != nil || len(h) != 0 {
		t.Fatal(h, err)
	}
	again, err := b.CommitKeys(ctx, first, 1, "late", "proof", []UniqueKey{free})
	if err != nil || again.Receipt != rec.Receipt || again.Value != "original" {
		t.Fatal(again, err)
	}
	if _, err = b.CommitKeys(ctx, second, 1, "different", "proof", []UniqueKey{free, {"names", "unique"}}); err != nil {
		t.Fatal(err)
	}
	other := first
	other.World = "other"
	if _, err = a.Lease(ctx, other, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = a.CommitKeys(ctx, other, 1, "original", "proof", []UniqueKey{shared}); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidKeys(t *testing.T) {
	key := UniqueKey{"a", "b"}
	for _, keys := range [][]UniqueKey{nil, {{"", "b"}}, {{"a", ""}}, {key, key}, {{"x", "\xff"}}, make([]UniqueKey, 17)} {
		if ValidKeys(keys) {
			t.Fatal(keys)
		}
	}
}
