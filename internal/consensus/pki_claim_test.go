// Copyright 2026 PgVillage
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied
// See the License for the specific language governing permissions and
// limitations under the License.

package consensus

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("PKI claim of a KVBackedStore", func() {
	var (
		ctx context.Context
		kv  *memKVStore
		s   *KVBackedStore
	)
	BeforeEach(func() {
		ctx = context.Background()
		kv = newMemKVStore()
		s = NewKVBackedStore(kv, "/orion/c1")
	})

	It("has no claim at first", func() {
		Expect(s.PKIClaim(ctx)).To(BeEmpty())
	})
	It("gives the claim to the first root, below the path of the cluster", func() {
		Expect(s.ClaimPKI(ctx, "aa")).To(Equal("aa"))
		Expect(kv.pairs).To(HaveKey("/orion/c1/pki/root"))
		Expect(s.PKIClaim(ctx)).To(Equal("aa"))
	})
	It("keeps the claim of the first root, and gives the same root the claim again", func() {
		Expect(s.ClaimPKI(ctx, "aa")).To(Equal("aa"))
		Expect(s.ClaimPKI(ctx, "bb")).To(Equal("aa"))
		Expect(s.ClaimPKI(ctx, "aa")).To(Equal("aa"))
	})
	It("releases only the claim of the same root", func() {
		Expect(s.ClaimPKI(ctx, "aa")).To(Equal("aa"))
		Expect(s.ReleasePKIClaim(ctx, "bb")).To(Succeed())
		Expect(s.PKIClaim(ctx)).To(Equal("aa"))
		Expect(s.ReleasePKIClaim(ctx, "aa")).To(Succeed())
		Expect(s.PKIClaim(ctx)).To(BeEmpty())
		Expect(s.ReleasePKIClaim(ctx, "aa")).To(Succeed())
	})
	It("returns the errors of the store", func() {
		kv.atomicPutErr = errors.New("put failed")
		_, err := s.ClaimPKI(ctx, "aa")
		Expect(err).To(MatchError("put failed"))
		kv.atomicPutErr = nil
		kv.getErr = errors.New("get failed")
		_, err = s.PKIClaim(ctx)
		Expect(err).To(MatchError("get failed"))
		Expect(s.ReleasePKIClaim(ctx, "aa")).To(MatchError("get failed"))
	})
})
