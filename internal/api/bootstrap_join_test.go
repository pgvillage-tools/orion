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
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

var _ = Describe("the join of the PKI", func() {
	passphrase := []byte("join-test-passphrase")
	var (
		b       *bootstrapper
		claimer *fakeClaimer
		ekm     []byte
		cliDir  string
		root    string
	)

	// newPKI creates a PKI like the cli has after the first bootstrap, and returns its cli directory and the
	// fingerprint of its root
	newPKI := func() (string, string) {
		GinkgoHelper()
		dir := GinkgoT().TempDir()
		opts := pki.InitOptions{CLIDir: filepath.Join(dir, "cli"), APIDir: filepath.Join(dir, "api"),
			CAPassphrase: passphrase}
		_, err := pki.Init(opts)
		Expect(err).NotTo(HaveOccurred())
		data, err := os.ReadFile(filepath.Join(opts.CLIDir, pki.CLICADir, "root.crt"))
		Expect(err).NotTo(HaveOccurred())
		block, _ := pem.Decode(data)
		rootCert, err := x509.ParseCertificate(block.Bytes)
		Expect(err).NotTo(HaveOccurred())
		return opts.CLIDir, rootFingerprint(rootCert)
	}

	BeforeEach(func() {
		cliDir, root = newPKI()
		claimer = &fakeClaimer{claim: root}
		b = newBootstrapper([]byte(testSecret), time.Hour)
		b.dir, b.sans, b.claimer = filepath.Join(GinkgoT().TempDir(), "api2"), []string{"api2", "10.0.0.2"}, claimer
		Expect(writeBootstrapState(b.dir, bootstrapState{State: stateBootstrapping, SecretSHA256: "abc"})).To(Succeed())
		ekm = []byte("connection")
		b.sessions[string(ekm)] = &bootstrapSession{proven: true, created: b.now()}
	})

	// signed returns what the cli sends for the certificate request req, signed by the PKI in dir
	signed := func(dir string, req []byte) endpoints.BootstrapJoin {
		GinkgoHelper()
		material, err := pki.SignJoinRequest(pki.SignJoinRequestOptions{CLIDir: dir, CAPassphrase: passphrase,
			Request: req})
		Expect(err).NotTo(HaveOccurred())
		return endpoints.BootstrapJoin{Chain: material.Chain, Root: material.Root, ClientCA: material.ClientCA}
	}

	It("makes a key and a request with the detected names and the extra ones, then stores the signed certificate",
		func(ctx SpecContext) {
			req, bErr := b.joinRequest(ctx, ekm, []string{"api2.example.org"}, "")
			Expect(bErr).To(BeNil())
			block, _ := pem.Decode(req)
			csr, err := x509.ParseCertificateRequest(block.Bytes)
			Expect(err).NotTo(HaveOccurred())
			Expect(csr.Subject.CommonName).To(Equal(pki.APIServerName))
			Expect(csr.DNSNames).To(ConsistOf("api2", "api2.example.org"))
			Expect(csr.IPAddresses).To(HaveLen(1))

			leaf, bErr := b.join(ctx, ekm, signed(cliDir, req))
			Expect(bErr).To(BeNil())
			Expect(leaf.Subject.CommonName).To(Equal(pki.APIServerName))

			files := pki.APIFiles(b.dir)
			Expect(files.Check()).To(Succeed())
			Expect(readBootstrapState(b.dir)).To(Equal(bootstrapState{State: stateHandedOver}),
				"no claim of its own, and the secret is gone")
			Expect(b.usedUp).To(BeTrue())
			Expect(claimer.claim).To(Equal(root), "the claim of the first api stays")
		})

	It("refuses to join when no api has the PKI", func(ctx SpecContext) {
		claimer.claim = ""
		_, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusConflict))
		Expect(bErr.detail).To(ContainSubstring("there is no PKI to join"))
	})

	It("refuses a certificate of another PKI", func(ctx SpecContext) {
		req, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		otherDir, _ := newPKI()
		_, bErr = b.join(ctx, ekm, signed(otherDir, req))
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusBadRequest))
		Expect(bErr.detail).To(ContainSubstring("isn't the root of the PKI of this cluster"))
		Expect(pki.APIFiles(b.dir).Check()).NotTo(Succeed(), "nothing stored")
	})

	It("accepts any PKI without a claimer (the kubernetes backend)", func(ctx SpecContext) {
		b.claimer = nil
		req, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		otherDir, _ := newPKI()
		_, bErr = b.join(ctx, ekm, signed(otherDir, req))
		Expect(bErr).To(BeNil())
	})

	It("needs a certificate request on the connection first", func(ctx SpecContext) {
		_, bErr := b.join(ctx, ekm, endpoints.BootstrapJoin{})
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusConflict))
	})

	It("only accepts the key of the last request", func(ctx SpecContext) {
		first, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		_, bErr = b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		_, bErr = b.join(ctx, ekm, signed(cliDir, first))
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.detail).To(ContainSubstring("isn't for the key of the certificate request"))
	})

	It("refuses an unknown key algorithm", func(ctx SpecContext) {
		_, bErr := b.joinRequest(ctx, ekm, nil, "dsa-512")
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusBadRequest))
	})

	It("refuses a client CA that isn't signed by the root", func(ctx SpecContext) {
		req, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		join := signed(cliDir, req)
		otherDir, _ := newPKI()
		join.ClientCA = signed(otherDir, req).ClientCA
		_, bErr = b.join(ctx, ekm, join)
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.detail).To(ContainSubstring("isn't a CA signed by the root"))
	})

	It("can't join after the secret is used up", func(ctx SpecContext) {
		req, bErr := b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).To(BeNil())
		_, bErr = b.join(ctx, ekm, signed(cliDir, req))
		Expect(bErr).To(BeNil())
		_, bErr = b.joinRequest(ctx, ekm, nil, "")
		Expect(bErr).NotTo(BeNil())
		Expect(bErr.status).To(Equal(http.StatusForbidden))
	})
})
