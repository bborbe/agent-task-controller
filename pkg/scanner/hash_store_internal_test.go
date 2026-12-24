// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"context"
	"strings"
	"testing"

	boltkv "github.com/bborbe/boltkv"
	libkv "github.com/bborbe/kv"
)

func testHash(t *testing.T, tail string) string {
	t.Helper()
	return strings.Repeat("0", 64-len(tail)) + tail
}

func TestKVHashStoreSaveLoadResetAndFormat(t *testing.T) {
	ctx := context.Background()
	db, err := boltkv.OpenTemp(ctx)
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	defer func() { _ = db.Close() }()

	store := NewKVHashStore(db, HashFormat)

	empty, err := store.Load(ctx)
	if err != nil || len(empty) != 0 {
		t.Fatalf("cold load = %v, %v; want empty, nil", empty, err)
	}

	err = store.Save(ctx, map[string]HashEntry{
		"24 Tasks/a.md": {
			Hash:           testHash(t, "aa"),
			TaskIdentifier: "11111111-1111-4111-8111-111111111111",
			Assignee:       "claude",
			Capped:         true,
			Phase:          "execution",
		},
		"24 Tasks/b.md": {
			Hash:           testHash(t, "bb"),
			TaskIdentifier: "22222222-2222-4222-8222-222222222222",
		},
	}, []string{"24 Tasks/old.md"})
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("load returned %d entries, want 2", len(got))
	}
	if got["24 Tasks/a.md"].TaskIdentifier != "11111111-1111-4111-8111-111111111111" ||
		got["24 Tasks/a.md"].Assignee != "claude" ||
		!got["24 Tasks/a.md"].Capped ||
		got["24 Tasks/a.md"].Phase != "execution" {
		t.Fatalf("entry a round-tripped as %+v", got["24 Tasks/a.md"])
	}
	if got["24 Tasks/a.md"].Hash != testHash(t, "aa") {
		t.Fatalf("entry a hash = %q", got["24 Tasks/a.md"].Hash)
	}

	if err := store.Save(ctx, nil, []string{"24 Tasks/b.md"}); err != nil {
		t.Fatalf("save delete: %v", err)
	}
	got, err = store.Load(ctx)
	if err != nil {
		t.Fatalf("load after delete: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("after delete %d entries, want 1", len(got))
	}
	if _, ok := got["24 Tasks/b.md"]; ok {
		t.Fatal("deleted entry still loaded")
	}

	// A store written under another hash format is cold, not compared.
	other := NewKVHashStore(db, "v0-other")
	foreign, err := other.Load(ctx)
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign format load = %v, %v; want empty, nil", foreign, err)
	}

	if err := store.Reset(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	reset, err := store.Load(ctx)
	if err != nil || len(reset) != 0 {
		t.Fatalf("load after reset = %v, %v; want empty, nil", reset, err)
	}
}

func TestKVHashStoreCorruptEntryIsAnError(t *testing.T) {
	ctx := context.Background()
	db, err := boltkv.OpenTemp(ctx)
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	defer func() { _ = db.Close() }()

	err = db.Update(ctx, func(ctx context.Context, tx libkv.Tx) error {
		files, err := tx.CreateBucketIfNotExists(ctx, libkv.NewBucketName(hashStoreFilesBucket))
		if err != nil {
			return err
		}
		meta, err := tx.CreateBucketIfNotExists(ctx, libkv.NewBucketName(hashStoreMetaBucket))
		if err != nil {
			return err
		}
		if err := meta.Put(ctx, []byte(hashStoreFormatKey), []byte(HashFormat)); err != nil {
			return err
		}
		return files.Put(ctx, []byte("24 Tasks/bad.md"), []byte("{not json"))
	})
	if err != nil {
		t.Fatalf("seed corrupt entry: %v", err)
	}

	store := NewKVHashStore(db, HashFormat)
	if _, err := store.Load(ctx); err == nil {
		t.Fatal("load of a corrupt entry returned nil error")
	}
}
