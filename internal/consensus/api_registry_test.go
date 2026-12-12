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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cluster "github.com/pgvillage-tools/orion/api/v1"
)

var _ = Describe("the registry of the apis in a KVBackedStore", func() {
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

	It("has no apis at first", func() {
		Expect(s.GetAPIsInfo(ctx)).To(BeEmpty())
	})
	It("stores every api under its uid, with the ttl, and lists them sorted on uid", func() {
		Expect(s.SetAPIInfo(ctx, &cluster.APIInfo{UID: "b:8443", Address: "b:8443"}, time.Minute)).To(Succeed())
		Expect(s.SetAPIInfo(ctx, &cluster.APIInfo{UID: "a:8443", Address: "a:8443", Version: "v1"}, time.Minute)).
			To(Succeed())
		Expect(kv.pairs).To(HaveKey("/orion/c1/apis/a:8443"))
		Expect(kv.ttls).To(HaveKeyWithValue("/orion/c1/apis/a:8443", time.Minute))
		apis, err := s.GetAPIsInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(apis).To(HaveLen(2))
		Expect(apis[0].UID).To(Equal("a:8443"))
		Expect(apis[0].Version).To(Equal("v1"))
		Expect(apis[1].UID).To(Equal("b:8443"))
	})
	It("replaces the info of an api", func() {
		Expect(s.SetAPIInfo(ctx, &cluster.APIInfo{UID: "a:8443", Version: "v1"}, time.Minute)).To(Succeed())
		Expect(s.SetAPIInfo(ctx, &cluster.APIInfo{UID: "a:8443", Version: "v2"}, time.Minute)).To(Succeed())
		apis, err := s.GetAPIsInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(apis).To(HaveLen(1))
		Expect(apis[0].Version).To(Equal("v2"))
	})
	It("returns the errors of the store", func() {
		kv.putErr = errors.New("put failed")
		Expect(s.SetAPIInfo(ctx, &cluster.APIInfo{UID: "a"}, time.Minute)).To(MatchError("put failed"))
		kv.listErr = errors.New("list failed")
		_, err := s.GetAPIsInfo(ctx)
		Expect(err).To(MatchError("list failed"))
	})
})
