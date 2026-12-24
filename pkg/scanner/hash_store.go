// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"context"
	"encoding/hex"
	"encoding/json"

	lib "github.com/bborbe/agent"
	"github.com/bborbe/errors"
	libkv "github.com/bborbe/kv"
)

// HashFormat identifies what the stored hash was computed over: the scanner
// renders each task through vault-api's typed read (renderTask) and hashes that
// rendering, so the vault-api version the rendering was verified against is part
// of the name. Bump it when a vault-api upgrade changes the rendering (a store
// written under another format is treated as cold and reset, publishing the whole
// vault once — the same cost as the mass diff a changed rendering causes anyway,
// but without mixing two hash meanings in one store).
const HashFormat = "v1-vaultapi-render-0.96.0"

const (
	hashStoreFilesBucket = "scanner_files"
	hashStoreMetaBucket  = "scanner_meta"
	hashStoreFormatKey   = "hash_format"
)

// HashEntry is the persisted form of one file's bookkeeping. Hash is hex so the
// value stays small and readable in the store.
type HashEntry struct {
	Hash           string `json:"hash"`
	TaskIdentifier string `json:"task_identifier"`
	Assignee       string `json:"assignee"`
	Capped         bool   `json:"capped"`
	Phase          string `json:"phase"`
}

//counterfeiter:generate -o ../../mocks/hash_store.go --fake-name HashStore . HashStore

// HashStore persists the scanner's per-file hash bookkeeping across restarts.
// The scanner reads it once at start and saves one batch per committed scan
// cycle, so a restart republishes only what changed while the controller was
// down instead of the whole vault.
type HashStore interface {
	// Load returns the persisted entries. A store that was never written — or
	// one written under another HashFormat — returns an empty map and no error.
	// A corrupt entry is an error: the caller starts empty and resets the store.
	Load(ctx context.Context) (map[string]HashEntry, error)
	// Save writes one cycle's committed entries and deleted paths in a single
	// transaction.
	Save(ctx context.Context, changed map[string]HashEntry, deleted []string) error
	// Reset clears the store so a corrupt or foreign-format store can be
	// replaced.
	Reset(ctx context.Context) error
}

// NewKVHashStore returns a HashStore backed by db, using the buckets
// scanner_files (path → HashEntry) and scanner_meta (hash_format).
func NewKVHashStore(db libkv.DB, format string) HashStore {
	return &kvHashStore{db: db, format: format}
}

type kvHashStore struct {
	db     libkv.DB
	format string
}

func (s *kvHashStore) Load(ctx context.Context) (map[string]HashEntry, error) {
	out := make(map[string]HashEntry)
	format := ""
	err := s.db.View(ctx, func(ctx context.Context, tx libkv.Tx) error {
		var formatErr error
		format, formatErr = storedHashFormat(ctx, tx)
		return formatErr
	})
	if err != nil {
		return nil, errors.Wrap(ctx, err, "load hash store")
	}
	if format != s.format {
		// Never written, or written under another hash meaning: clear the stale
		// entries and record this format, so the store starts cold and no old
		// entry survives to be compared against a hash of different bytes.
		if err := s.resetForFormat(ctx); err != nil {
			return nil, errors.Wrap(ctx, err, "reset hash store for format")
		}
		return out, nil
	}
	err = s.db.View(ctx, func(ctx context.Context, tx libkv.Tx) error {
		return s.loadEntries(ctx, tx, out)
	})
	if err != nil {
		return nil, errors.Wrap(ctx, err, "load hash store")
	}
	return out, nil
}

// resetForFormat clears every stale entry and records this store's format in
// one transaction. A cold store (no buckets) is simply stamped.
func (s *kvHashStore) resetForFormat(ctx context.Context) error {
	return s.db.Update(ctx, func(ctx context.Context, tx libkv.Tx) error {
		if err := tx.DeleteBucket(ctx, libkv.NewBucketName(hashStoreFilesBucket)); err != nil &&
			!errors.Is(err, libkv.ErrBucketNotFound) {
			return err
		}
		meta, err := tx.CreateBucketIfNotExists(
			ctx,
			libkv.NewBucketName(hashStoreMetaBucket),
		)
		if err != nil {
			return err
		}
		return meta.Put(ctx, []byte(hashStoreFormatKey), []byte(s.format))
	})
}

// storedHashFormat returns the format recorded in the meta bucket, or "" when
// the store has never been written.
func storedHashFormat(ctx context.Context, tx libkv.Tx) (string, error) {
	meta, err := tx.Bucket(ctx, libkv.NewBucketName(hashStoreMetaBucket))
	if err != nil {
		if errors.Is(err, libkv.ErrBucketNotFound) {
			return "", nil
		}
		return "", err
	}
	formatItem, err := meta.Get(ctx, []byte(hashStoreFormatKey))
	if err != nil {
		return "", err
	}
	if !formatItem.Exists() {
		return "", nil
	}
	format := ""
	if err := formatItem.Value(func(val []byte) error {
		format = string(val)
		return nil
	}); err != nil {
		return "", err
	}
	return format, nil
}

// loadEntries reads every persisted entry from the files bucket into out.
func (s *kvHashStore) loadEntries(
	ctx context.Context,
	tx libkv.Tx,
	out map[string]HashEntry,
) error {
	bucket, err := tx.Bucket(ctx, libkv.NewBucketName(hashStoreFilesBucket))
	if err != nil {
		if errors.Is(err, libkv.ErrBucketNotFound) {
			return nil
		}
		return err
	}
	return libkv.ForEach(ctx, bucket, func(item libkv.Item) error {
		return item.Value(func(raw []byte) error {
			entry, decodeErr := decodeHashEntry(ctx, string(item.Key()), raw)
			if decodeErr != nil {
				return decodeErr
			}
			out[string(item.Key())] = entry
			return nil
		})
	})
}

// decodeHashEntry decodes one stored entry; a value that is not a HashEntry is
// an error so the caller can treat the store as corrupt.
func decodeHashEntry(ctx context.Context, relPath string, raw []byte) (HashEntry, error) {
	var entry HashEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return HashEntry{}, errors.Wrapf(ctx, err, "decode hash entry %s", relPath)
	}
	return entry, nil
}

func (s *kvHashStore) Save(
	ctx context.Context,
	changed map[string]HashEntry,
	deleted []string,
) error {
	err := s.db.Update(ctx, func(ctx context.Context, tx libkv.Tx) error {
		files, err := tx.CreateBucketIfNotExists(
			ctx,
			libkv.NewBucketName(hashStoreFilesBucket),
		)
		if err != nil {
			return errors.Wrap(ctx, err, "create hash files bucket")
		}
		meta, err := tx.CreateBucketIfNotExists(
			ctx,
			libkv.NewBucketName(hashStoreMetaBucket),
		)
		if err != nil {
			return errors.Wrap(ctx, err, "create hash meta bucket")
		}
		if err := meta.Put(
			ctx,
			[]byte(hashStoreFormatKey),
			[]byte(s.format),
		); err != nil {
			return errors.Wrap(ctx, err, "put hash format")
		}
		for relPath, entry := range changed {
			raw, err := json.Marshal(entry)
			if err != nil {
				return errors.Wrapf(ctx, err, "encode hash entry %s", relPath)
			}
			if err := files.Put(ctx, []byte(relPath), raw); err != nil {
				return errors.Wrapf(ctx, err, "put hash entry %s", relPath)
			}
		}
		for _, relPath := range deleted {
			if err := files.Delete(ctx, []byte(relPath)); err != nil {
				return errors.Wrapf(ctx, err, "delete hash entry %s", relPath)
			}
		}
		return nil
	})
	if err != nil {
		return errors.Wrap(ctx, err, "save hash store")
	}
	return nil
}

func (s *kvHashStore) Reset(ctx context.Context) error {
	err := s.db.Update(ctx, func(ctx context.Context, tx libkv.Tx) error {
		for _, name := range []string{hashStoreFilesBucket, hashStoreMetaBucket} {
			if err := tx.DeleteBucket(ctx, libkv.NewBucketName(name)); err != nil &&
				!errors.Is(err, libkv.ErrBucketNotFound) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return errors.Wrap(ctx, err, "reset hash store")
	}
	return nil
}

// fileEntryToHashEntry converts the scanner's bookkeeping into its persisted form.
func fileEntryToHashEntry(entry fileEntry) HashEntry {
	return HashEntry{
		Hash:           hex.EncodeToString(entry.hash[:]),
		TaskIdentifier: string(entry.taskIdentifier),
		Assignee:       string(entry.assignee),
		Capped:         entry.capped,
		Phase:          entry.phase,
	}
}

// hashEntryToFileEntry converts a persisted entry back into the scanner's
// bookkeeping. A hash that is not valid hex is an error, so a corrupt store is
// reported rather than silently compared as an empty hash.
func hashEntryToFileEntry(ctx context.Context, entry HashEntry) (fileEntry, error) {
	raw, err := hex.DecodeString(entry.Hash)
	if err != nil {
		return fileEntry{}, errors.Wrapf(ctx, err, "decode hash %q", entry.Hash)
	}
	var hash [32]byte
	if len(raw) != len(hash) {
		return fileEntry{}, errors.Errorf(
			ctx,
			"hash has %d bytes, want %d",
			len(raw),
			len(hash),
		)
	}
	copy(hash[:], raw)
	return fileEntry{
		hash:           hash,
		taskIdentifier: lib.TaskIdentifier(entry.TaskIdentifier),
		assignee:       lib.TaskAssignee(entry.Assignee),
		capped:         entry.Capped,
		phase:          entry.Phase,
	}, nil
}
