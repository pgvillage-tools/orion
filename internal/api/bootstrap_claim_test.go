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
	"errors"
	"net/http"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// fakeClaimer is a PKIClaimer in memory; err makes every call fail
type fakeClaimer struct {
	claim string
	err   error
}

func (f *fakeClaimer) ClaimPKI(_ context.Context, fp string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.claim == "" {
		f.claim = fp
	}
	return f.claim, nil
}

func (f *fakeClaimer) PKIClaim(context.Context) (string, error) { return f.claim, f.err }

func (f *fakeClaimer) ReleasePKIClaim(_ context.Context, fp string) error {
	if f.err != nil {
		return f.err
	}
	if f.claim == fp {
		f.claim = ""
	}
	return nil
}

var _ = Describe("the claim on the PKI", func() {
	var (
		b       *bootstrapper
		claimer *fakeClaimer
		ekm     []byte
		root    string
	)

	BeforeEach(func() {
		dir := filepath.Join(GinkgoT().TempDir(), "api")
		claimer = &fakeClaimer{}
		b = newBootstrapper([]byte(testSecret), time.Hour)
		b.dir, b.claimer = dir, claimer
		Expect(writeBootstrapState(dir, bootstrapState{State: stateBootstrapping, SecretSHA256: "abc"})).To(Succeed())
		chain, err := pki.Generate(pki.InitOptions{APISANs: []string{"localhost"}})
		Expect(err).NotTo(HaveOccurred())
		root = rootFingerprint(chain.Root.Cert.X509())
		ekm = []byte("connection")
		// a proven connection that got an archive
		b.sessions[string(ekm)] = &bootstrapSession{proven: true, created: b.now(), chain: chain,
			archive: &endpoints.BootstrapArchive{}}
	})

	It("is taken by the first bootstrap, before the hand-over, and noted in the state", func(ctx SpecContext) {
		Expect(b.stored(ctx, ekm)).To(BeNil())
		Expect(claimer.claim).To(Equal(root))
		Expect(readBootstrapState(b.dir)).To(Equal(bootstrapState{State: stateHandedOver, ClaimedRoot: root}))
	})

	It("refuses an archive and stored when another root has the claim", func(ctx SpecContext) {
		claimer.claim = "other"
		bErr := b.checkUnclaimed(ctx)
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusConflict))
		Expect(bErr.detail).To(ContainSubstring("bootstrapped already, by another api (root other)"))

		bErr = b.stored(ctx, ekm)
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusConflict))
		Expect(claimer.claim).To(Equal("other"))
		state, err := readBootstrapState(b.dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(state.State).To(Equal(stateBootstrapping), "no hand-over")
	})

	It("answers 503 when the store fails", func(ctx SpecContext) {
		claimer.err = errors.New("store down")
		Expect(b.checkUnclaimed(ctx).status).To(Equal(http.StatusServiceUnavailable))
		Expect(b.stored(ctx, ekm).status).To(Equal(http.StatusServiceUnavailable))
	})

	It("is not needed without a claimer (the kubernetes backend)", func(ctx SpecContext) {
		b.claimer = nil
		Expect(b.checkUnclaimed(ctx)).To(BeNil())
		Expect(b.stored(ctx, ekm)).To(BeNil())
		Expect(readBootstrapState(b.dir)).To(Equal(bootstrapState{State: stateHandedOver}))
	})

	Context("releaseClaim", func() {
		It("releases only the claim of the root this api noted", func(ctx SpecContext) {
			claimer.claim = "aa"
			Expect(releaseClaim(ctx, claimer, time.Second, "bb")).To(Succeed())
			Expect(claimer.claim).To(Equal("aa"))
			Expect(releaseClaim(ctx, claimer, time.Second, "aa")).To(Succeed())
			Expect(claimer.claim).To(BeEmpty())
		})

		It("does nothing without a noted root or a claimer", func(ctx SpecContext) {
			claimer.claim = "aa"
			Expect(releaseClaim(ctx, claimer, time.Second, "")).To(Succeed())
			Expect(releaseClaim(ctx, nil, time.Second, "aa")).To(Succeed())
			Expect(claimer.claim).To(Equal("aa"))
		})

		It("returns the error of the store", func(ctx SpecContext) {
			claimer.err = errors.New("store down")
			Expect(releaseClaim(ctx, claimer, 0, "aa")).To(MatchError(ContainSubstring("store down")))
		})
	})
})
