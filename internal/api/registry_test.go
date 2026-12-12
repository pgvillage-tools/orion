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
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/pki"
	"github.com/prometheus/client_golang/prometheus"
)

// registryStore is a store with a registry of apis in memory; err makes the registry calls fail
type registryStore struct {
	consensus.Store
	mu   sync.Mutex
	apis apiv1.APIsInfo
	ttls []time.Duration
	err  error
}

func (r *registryStore) SetAPIInfo(_ context.Context, info *apiv1.APIInfo, ttl time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.apis = append(r.apis, info)
	r.ttls = append(r.ttls, ttl)
	return nil
}

func (r *registryStore) GetAPIsInfo(context.Context) (apiv1.APIsInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.apis, r.err
}

func (r *registryStore) published() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.apis)
}

var _ = Describe("the registry of the apis", func() {
	Context("advertiseAddress", func() {
		It("is the advertise address with its port", func() {
			Expect(advertiseAddress("api1.example.org:9443", 8443)).To(Equal("api1.example.org:9443"))
		})
		It("adds the port to an advertise address without one", func() {
			Expect(advertiseAddress("api1.example.org", 8443)).To(Equal("api1.example.org:8443"))
			Expect(advertiseAddress("10.0.0.1", 8443)).To(Equal("10.0.0.1:8443"))
		})
		It("is the hostname with the port by default", func() {
			host, err := os.Hostname()
			Expect(err).NotTo(HaveOccurred())
			Expect(advertiseAddress("", 8443)).To(Equal(net.JoinHostPort(host, "8443")))
		})
	})

	Context("with the certificates of an api", func() {
		var (
			h     *Handlers
			store *registryStore
		)
		BeforeEach(func() {
			dir := GinkgoT().TempDir()
			opts := pki.InitOptions{CLIDir: filepath.Join(dir, "cli"), APIDir: filepath.Join(dir, "api")}
			_, err := pki.Init(opts)
			Expect(err).NotTo(HaveOccurred())
			reloader, err := newCertReloader(pki.APIFiles(opts.APIDir), newAPIMetrics(prometheus.NewRegistry()))
			Expect(err).NotTo(HaveOccurred())
			store = &registryStore{}
			h = NewHandlers(store, nil, nil)
			h.certs, h.version = reloader, "v9.9.9"
		})

		It("describes the api: its address, certificate, client CAs and version", func() {
			now := time.Now()
			info := h.apiInfo("api1:8443", now)
			cert := h.certs.certificates()[0]
			Expect(info.UID).To(Equal("api1:8443"))
			Expect(info.Address).To(Equal("api1:8443"))
			Expect(info.CertificateSerial).To(Equal(hex.EncodeToString(cert.SerialNumber.Bytes())))
			Expect(info.CertificateNotAfter).To(Equal(cert.NotAfter))
			Expect(info.ClientCASerials).To(HaveLen(1))
			Expect(info.Version).To(Equal("v9.9.9"))
			Expect(info.Seen).To(Equal(now))
		})

		It("publishes right away and then every interval, with the ttl, until it stops", func(ctx SpecContext) {
			publishCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.publishAPIInfo(publishCtx, store, "api1:8443", 10*time.Millisecond)
			}()
			Eventually(store.published).Should(BeNumerically(">=", 2))
			cancel()
			Eventually(done).Should(BeClosed())
			store.mu.Lock()
			defer store.mu.Unlock()
			Expect(store.ttls[0]).To(Equal(apiInfoTTL))
			Expect(store.apis[0].Address).To(Equal("api1:8443"))
		})

		It("keeps trying when the store fails", func(ctx SpecContext) {
			store.err = errors.New("store down")
			publishCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			h.publishAPIInfo(publishCtx, store, "api1:8443", 10*time.Millisecond)
			Expect(store.published()).To(BeZero())
		})

		It("lists the apis of the store", func() {
			store.apis = apiv1.APIsInfo{{UID: "a:8443", Address: "a:8443"}, {UID: "b:8443", Address: "b:8443"}}
			w := httptest.NewRecorder()
			h.APIsHandler(w, httptest.NewRequest(http.MethodGet, "/v1/apis", nil))
			Expect(w.Code).To(Equal(http.StatusOK))
			var apis apiv1.APIsInfo
			Expect(json.Unmarshal(w.Body.Bytes(), &apis)).To(Succeed())
			Expect(apis).To(HaveLen(2))
			Expect(apis[1].Address).To(Equal("b:8443"))
		})

		It("answers a failing store with 500", func() {
			store.err = errors.New("store down")
			w := httptest.NewRecorder()
			h.APIsHandler(w, httptest.NewRequest(http.MethodGet, "/v1/apis", nil))
			Expect(w.Code).To(Equal(http.StatusInternalServerError))
		})
	})

	It("lists no apis with a store that has no registry", func() {
		h := NewHandlers(nil, nil, nil)
		w := httptest.NewRecorder()
		h.APIsHandler(w, httptest.NewRequest(http.MethodGet, "/v1/apis", nil))
		Expect(w.Code).To(Equal(http.StatusOK))
		Expect(w.Body.String()).To(MatchJSON("[]"))
	})
})
