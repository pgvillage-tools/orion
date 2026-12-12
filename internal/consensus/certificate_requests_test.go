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
	cluster "github.com/pgvillage-tools/orion/api/v1"
)

var _ = Describe("the certificate requests in a KVBackedStore", func() {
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

	It("has no requests at first", func() {
		Expect(s.GetCertificateRequests(ctx)).To(BeEmpty())
		req, pair, err := s.GetCertificateRequest(ctx, "k1")
		Expect(err).NotTo(HaveOccurred())
		Expect(req).To(BeNil())
		Expect(pair).To(BeNil())
	})
	It("stores every request under its uid, without a ttl, and lists them sorted on uid", func() {
		Expect(s.PutCertificateRequest(ctx, &cluster.CertificateRequest{UID: "k2", Request: []byte("r2")})).
			To(Succeed())
		Expect(s.PutCertificateRequest(ctx, &cluster.CertificateRequest{UID: "k1", Request: []byte("r1")})).
			To(Succeed())
		Expect(kv.pairs).To(HaveKey("/orion/c1/certificates/k1"))
		Expect(kv.ttls).NotTo(HaveKey("/orion/c1/certificates/k1"))
		requests, err := s.GetCertificateRequests(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(requests).To(HaveLen(2))
		Expect(requests[0].UID).To(Equal("k1"))
		Expect(requests[1].Request).To(Equal([]byte("r2")))
	})
	It("writes a signed certificate only when the request didn't change", func() {
		Expect(s.PutCertificateRequest(ctx, &cluster.CertificateRequest{UID: "k1", Request: []byte("r1")})).
			To(Succeed())
		req, pair, err := s.GetCertificateRequest(ctx, "k1")
		Expect(err).NotTo(HaveOccurred())
		Expect(req.Pending()).To(BeTrue())

		// the keeper makes a new request in the meantime
		Expect(s.PutCertificateRequest(ctx, &cluster.CertificateRequest{UID: "k1", Request: []byte("r2")})).
			To(Succeed())
		req.Chain = []byte("chain")
		Expect(s.AtomicPutCertificateRequest(ctx, req, pair)).To(MatchError(ErrKeyModified))

		req, pair, err = s.GetCertificateRequest(ctx, "k1")
		Expect(err).NotTo(HaveOccurred())
		req.Chain = []byte("chain")
		Expect(s.AtomicPutCertificateRequest(ctx, req, pair)).To(Succeed())
		req, _, err = s.GetCertificateRequest(ctx, "k1")
		Expect(err).NotTo(HaveOccurred())
		Expect(req.Pending()).To(BeFalse())
		Expect(req.Request).To(Equal([]byte("r2")))
	})
	It("returns the errors of the store", func() {
		kv.putErr = errors.New("put failed")
		Expect(s.PutCertificateRequest(ctx, &cluster.CertificateRequest{UID: "k1"})).To(MatchError("put failed"))
		kv.getErr = errors.New("get failed")
		_, _, err := s.GetCertificateRequest(ctx, "k1")
		Expect(err).To(MatchError("get failed"))
		kv.listErr = errors.New("list failed")
		_, err = s.GetCertificateRequests(ctx)
		Expect(err).To(MatchError("list failed"))
	})
	It("fails on a value that isn't a request", func() {
		kv.pairs["/orion/c1/certificates/k1"] = &KVPair{Key: "/orion/c1/certificates/k1", Value: []byte("{")}
		_, _, err := s.GetCertificateRequest(ctx, "k1")
		Expect(err).To(HaveOccurred())
	})
})
