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

package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/auth"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// requestsStore is a store with certificate requests and a claim on the PKI in memory; err makes the calls fail
type requestsStore struct {
	consensus.Store
	mu       sync.Mutex
	requests map[string]*apiv1.CertificateRequest
	index    map[string]uint64
	claim    string
	err      error
	// beforePut runs before an atomic put, e.g. to change the request in the meantime
	beforePut func()
}

func newRequestsStore() *requestsStore {
	return &requestsStore{requests: map[string]*apiv1.CertificateRequest{}, index: map[string]uint64{}}
}

func (s *requestsStore) PutCertificateRequest(_ context.Context, req *apiv1.CertificateRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	copied := *req
	s.requests[req.UID] = &copied
	s.index[req.UID]++
	return nil
}

func (s *requestsStore) GetCertificateRequest(_ context.Context, uid string) (*apiv1.CertificateRequest,
	*consensus.KVPair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, nil, s.err
	}
	req, ok := s.requests[uid]
	if !ok {
		return nil, nil, nil
	}
	copied := *req
	return &copied, &consensus.KVPair{Key: uid, LastIndex: s.index[uid]}, nil
}

func (s *requestsStore) GetCertificateRequests(context.Context) (apiv1.CertificateRequests, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	var requests apiv1.CertificateRequests
	for _, req := range s.requests {
		requests = append(requests, req)
	}
	return requests, nil
}

func (s *requestsStore) AtomicPutCertificateRequest(ctx context.Context, req *apiv1.CertificateRequest,
	previous *consensus.KVPair) error {
	if s.beforePut != nil {
		s.beforePut()
	}
	s.mu.Lock()
	if previous == nil || s.index[req.UID] != previous.LastIndex {
		s.mu.Unlock()
		return consensus.ErrKeyModified
	}
	s.mu.Unlock()
	return s.PutCertificateRequest(ctx, req)
}

func (s *requestsStore) ClaimPKI(context.Context, string) (string, error) { return s.claim, nil }
func (s *requestsStore) PKIClaim(context.Context) (string, error)         { return s.claim, s.err }
func (s *requestsStore) ReleasePKIClaim(context.Context, string) error    { return nil }

var _ = Describe("the certificate requests of the keepers", func() {
	const keeper = "keeper1"
	passphrase := []byte("requests-test-passphrase")
	var (
		h       *Handlers
		store   *requestsStore
		cliDir  string
		request []byte
		key     *ecdsa.PrivateKey
	)

	csr := func(cn string) []byte {
		GinkgoHelper()
		der, err := x509.CreateCertificateRequest(rand.Reader,
			&x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}, DNSNames: []string{"db1"}}, key)
		Expect(err).NotTo(HaveOccurred())
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	}
	signed := func(req []byte) endpoints.SignedCertificate {
		GinkgoHelper()
		result, err := pki.SignPostgresRequest(pki.SignPostgresRequestOptions{CLIDir: cliDir,
			CAPassphrase: passphrase, Request: req})
		Expect(err).NotTo(HaveOccurred())
		return endpoints.SignedCertificate{Request: req, Chain: result.Chain, Root: result.Root}
	}
	put := func(identity string, uid string, body any) *httptest.ResponseRecorder {
		GinkgoHelper()
		data, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		r := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(data))
		r.SetPathValue("uid", uid)
		if identity != "" {
			r = r.WithContext(auth.WithIdentity(r.Context(), &auth.Identity{Name: identity}))
		}
		w := httptest.NewRecorder()
		h.SignedCertificateHandler(w, r)
		return w
	}
	rootFP := func(root []byte) string {
		GinkgoHelper()
		cert, err := parseOne(root, "root")
		Expect(err).NotTo(HaveOccurred())
		return rootFingerprint(cert)
	}

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		cliDir = filepath.Join(dir, "cli")
		_, err := pki.Init(pki.InitOptions{CLIDir: cliDir, APIDir: filepath.Join(dir, "api"),
			CAPassphrase: passphrase})
		Expect(err).NotTo(HaveOccurred())
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Expect(err).NotTo(HaveOccurred())
		request = csr(pki.PostgresServerName)
		store = newRequestsStore()
		Expect(store.PutCertificateRequest(context.Background(),
			&apiv1.CertificateRequest{UID: keeper, Request: request})).To(Succeed())
		h = NewHandlers(store, nil, nil)
	})

	Context("listing", func() {
		get := func() *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			h.CertificateRequestsHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
			return w
		}
		It("returns the requests", func() {
			w := get()
			Expect(w.Code).To(Equal(http.StatusOK))
			var requests apiv1.CertificateRequests
			Expect(json.Unmarshal(w.Body.Bytes(), &requests)).To(Succeed())
			Expect(requests).To(HaveLen(1))
			Expect(requests[0].Pending()).To(BeTrue())
		})
		It("returns none for a store without requests", func() {
			h = NewHandlers(nil, nil, nil)
			w := get()
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(w.Body.String()).To(MatchJSON("[]"))
		})
		It("fails when the store fails", func() {
			store.err = errors.New("boom")
			Expect(get().Code).To(Equal(http.StatusInternalServerError))
		})
	})

	It("stores the signed certificate of the request", func() {
		body := signed(request)
		store.claim = rootFP(body.Root)
		w := put(pki.CLIClientName, keeper, body)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		req, _, err := store.GetCertificateRequest(context.Background(), keeper)
		Expect(err).NotTo(HaveOccurred())
		Expect(req.Pending()).To(BeFalse())
		Expect(req.Chain).To(Equal(body.Chain))
		Expect(req.Root).To(Equal(body.Root))
		Expect(req.SignTime).To(BeTemporally("~", time.Now(), time.Minute))
	})

	DescribeTable("refuses",
		func(change func(body *endpoints.SignedCertificate) (string, string), code int, detail string) {
			body := signed(request)
			identity, uid := change(&body)
			w := put(identity, uid, body)
			Expect(w.Code).To(Equal(code))
			Expect(w.Body.String()).To(ContainSubstring(detail))
		},
		Entry("a client that isn't the cli", func(*endpoints.SignedCertificate) (string, string) {
			return "someone", keeper
		}, http.StatusForbidden, "only orion-cli"),
		Entry("a keeper without a request", func(*endpoints.SignedCertificate) (string, string) {
			return pki.CLIClientName, "keeper2"
		}, http.StatusNotFound, "has no certificate request"),
		Entry("a certificate for an older request", func(body *endpoints.SignedCertificate) (string, string) {
			body.Request = []byte("an older request")
			return pki.CLIClientName, keeper
		}, http.StatusConflict, "made a new certificate request"),
		Entry("a chain without the intermediate", func(body *endpoints.SignedCertificate) (string, string) {
			block, _ := pem.Decode(body.Chain)
			body.Chain = pem.EncodeToMemory(block)
			return pki.CLIClientName, keeper
		}, http.StatusBadRequest, "got 1 certificates"),
		Entry("another root", func(body *endpoints.SignedCertificate) (string, string) {
			body.Root = body.Chain[:0]
			return pki.CLIClientName, keeper
		}, http.StatusBadRequest, "root"),
	)

	It("refuses a root that isn't the root of the PKI of the cluster", func() {
		store.claim = "another-fingerprint"
		Expect(put(pki.CLIClientName, keeper, signed(request)).Body.String()).
			To(ContainSubstring("isn't the root of the PKI of this cluster"))
	})

	It("refuses a certificate for another key", func() {
		other := signed(request)
		var err error
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Expect(err).NotTo(HaveOccurred())
		body := signed(csr(pki.PostgresServerName))
		body.Request = other.Request
		w := put(pki.CLIClientName, keeper, body)
		Expect(w.Code).To(Equal(http.StatusBadRequest))
		Expect(w.Body.String()).To(ContainSubstring("isn't for the key of the certificate request"))
	})

	It("refuses a certificate of the server intermediate", func() {
		body := signed(request)
		server, err := pki.LoadIntermediate(cliDir, pki.ServerIntermediate, passphrase)
		Expect(err).NotTo(HaveOccurred())
		block, _ := pem.Decode(body.Chain)
		body.Chain = append(pem.EncodeToMemory(block), server.Cert.PEM...)
		w := put(pki.CLIClientName, keeper, body)
		Expect(w.Code).To(Equal(http.StatusBadRequest))
		Expect(w.Body.String()).To(ContainSubstring("isn't the postgres intermediate"))
	})

	It("refuses when the keeper made a new request while it checked", func() {
		store.beforePut = func() {
			Expect(store.PutCertificateRequest(context.Background(),
				&apiv1.CertificateRequest{UID: keeper, Request: request})).To(Succeed())
		}
		Expect(put(pki.CLIClientName, keeper, signed(request)).Code).To(Equal(http.StatusConflict))
	})

	It("answers 501 with a store without requests", func() {
		h = NewHandlers(nil, nil, nil)
		Expect(put(pki.CLIClientName, keeper, signed(request)).Code).To(Equal(http.StatusNotImplemented))
	})

	It("fails when the store fails", func() {
		store.err = errors.New("boom")
		Expect(put(pki.CLIClientName, keeper, signed(request)).Code).To(Equal(http.StatusInternalServerError))
	})

	It("refuses an invalid body", func() {
		r := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader([]byte("{")))
		r.SetPathValue("uid", keeper)
		r = r.WithContext(auth.WithIdentity(r.Context(), &auth.Identity{Name: pki.CLIClientName}))
		w := httptest.NewRecorder()
		h.SignedCertificateHandler(w, r)
		Expect(w.Code).To(Equal(http.StatusBadRequest))
	})
})
