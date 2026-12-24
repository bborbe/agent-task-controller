// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"context"
	"strings"

	boltkv "github.com/bborbe/boltkv"
	libkv "github.com/bborbe/kv"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("KVHashStore", func() {
	var (
		ctx   context.Context
		db    libkv.DB
		store HashStore
	)

	hashOf := func(tail string) string {
		return strings.Repeat("0", 64-len(tail)) + tail
	}

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		db, err = boltkv.OpenTemp(ctx)
		Expect(err).To(BeNil())
		store = NewKVHashStore(db, HashFormat)
	})

	AfterEach(func() {
		Expect(db.Close()).To(Succeed())
	})

	It("round-trips entries, deletes, resets and ignores another format", func() {
		empty, err := store.Load(ctx)
		Expect(err).To(BeNil())
		Expect(empty).To(BeEmpty())

		Expect(store.Save(ctx, map[string]HashEntry{
			"24 Tasks/a.md": {
				Hash:           hashOf("aa"),
				TaskIdentifier: "11111111-1111-4111-8111-111111111111",
				Assignee:       "claude",
				Capped:         true,
				Phase:          "execution",
			},
			"24 Tasks/b.md": {
				Hash:           hashOf("bb"),
				TaskIdentifier: "22222222-2222-4222-8222-222222222222",
			},
		}, []string{"24 Tasks/old.md"})).To(Succeed())

		got, err := store.Load(ctx)
		Expect(err).To(BeNil())
		Expect(got).To(HaveLen(2))
		Expect(got["24 Tasks/a.md"]).To(Equal(HashEntry{
			Hash:           hashOf("aa"),
			TaskIdentifier: "11111111-1111-4111-8111-111111111111",
			Assignee:       "claude",
			Capped:         true,
			Phase:          "execution",
		}))

		Expect(store.Save(ctx, nil, []string{"24 Tasks/b.md"})).To(Succeed())
		got, err = store.Load(ctx)
		Expect(err).To(BeNil())
		Expect(got).To(HaveLen(1))
		Expect(got).NotTo(HaveKey("24 Tasks/b.md"))

		Expect(store.Reset(ctx)).To(Succeed())
		reset, err := store.Load(ctx)
		Expect(err).To(BeNil())
		Expect(reset).To(BeEmpty())
	})

	It("clears stale entries written under another format", func() {
		old := NewKVHashStore(db, "v0-old-format")
		Expect(old.Save(ctx, map[string]HashEntry{
			"24 Tasks/stale.md": {Hash: hashOf("cc"), TaskIdentifier: "stale"},
		}, nil)).To(Succeed())

		// A store under the current format sees a foreign store as cold and
		// clears it, so no old-format entry survives to be compared later.
		got, err := store.Load(ctx)
		Expect(err).To(BeNil())
		Expect(got).To(BeEmpty())

		again, err := old.Load(ctx)
		Expect(err).To(BeNil())
		Expect(again).To(BeEmpty())
	})

	It("reports a corrupt entry as an error", func() {
		Expect(db.Update(ctx, func(ctx context.Context, tx libkv.Tx) error {
			files, err := tx.CreateBucketIfNotExists(
				ctx,
				libkv.NewBucketName(hashStoreFilesBucket),
			)
			if err != nil {
				return err
			}
			meta, err := tx.CreateBucketIfNotExists(
				ctx,
				libkv.NewBucketName(hashStoreMetaBucket),
			)
			if err != nil {
				return err
			}
			if err := meta.Put(
				ctx,
				[]byte(hashStoreFormatKey),
				[]byte(HashFormat),
			); err != nil {
				return err
			}
			return files.Put(ctx, []byte("24 Tasks/bad.md"), []byte("{not json"))
		})).To(Succeed())

		_, err := store.Load(ctx)
		Expect(err).To(HaveOccurred())
	})
})
