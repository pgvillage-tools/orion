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

package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

var _ = Describe("pki sign", func() {
	var (
		api      *fakeAPI
		cliDir   string
		key      *ecdsa.PrivateKey
		requests apiv1.CertificateRequests
		putCode  int
	)

	csr := func(cn string, names ...string) []byte {
		GinkgoHelper()
		der, err := x509.CreateCertificateRequest(rand.Reader,
			&x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}, DNSNames: names}, key)
		Ω(err).NotTo(HaveOccurred())
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	}
	putPath := func(uid string) string {
		GinkgoHelper()
		ep, err := endpoints.CertificateRequestEndPoint.Specific(map[string]string{"uid": uid})
		Ω(err).NotTo(HaveOccurred())
		return "/v1/" + string(ep)
	}

	BeforeEach(func() {
		cliDir = GinkgoT().TempDir()
		apiDir := filepath.Join(GinkgoT().TempDir(), "api")
		usePKIDir(cliDir)
		_, _, err := run("pki", "init", "--api-dir", apiDir)
		Ω(err).NotTo(HaveOccurred())
		tlsConfig, err := pki.APIFiles(apiDir).ServerConfig()
		Ω(err).NotTo(HaveOccurred())
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Ω(err).NotTo(HaveOccurred())
		requests = nil
		putCode = http.StatusOK
		api = newFakeAPIWithTLS(tlsConfig)
		api.handle(endpoints.CertificateRequestsEndPoint.Route(endpoints.MethodGet),
			func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, requests, "") })
		api.handle(endpoints.CertificateRequestEndPoint.Route(endpoints.MethodPut),
			func(w http.ResponseWriter, r *http.Request) {
				if putCode != http.StatusOK {
					endpoints.WriteProblem(w, putCode, "keeper made a new certificate request")
					return
				}
				var signed endpoints.SignedCertificate
				Ω(json.NewDecoder(r.Body).Decode(&signed)).To(Succeed())
				writeJSON(w, http.StatusOK, apiv1.CertificateRequest{UID: r.PathValue("uid"),
					Request: signed.Request, Chain: signed.Chain, Root: signed.Root}, "")
			})
	})

	It("says so when there is nothing to sign", func() {
		requests = apiv1.CertificateRequests{{UID: "k1", Request: csr(pki.PostgresServerName, "db1"),
			Chain: []byte("signed")}}
		out, _, err := api.run("pki", "sign")
		Ω(err).NotTo(HaveOccurred())
		Ω(out).To(Equal("There are no pending certificate requests\n"))
		Ω(api.requestsTo(http.MethodPut, putPath("k1"))).To(BeEmpty())
	})

	It("lists the pending requests with --dry-run, without signing them", func() {
		requests = apiv1.CertificateRequests{{UID: "k1", Request: csr(pki.PostgresServerName, "db1", "localhost"),
			RequestTime: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}}
		out, _, err := api.run("pki", "sign", "--dry-run")
		Ω(err).NotTo(HaveOccurred())
		Ω(out).To(Equal("Keeper k1 requested a certificate at 2026-12-12T10:00:00Z for: db1, localhost\n"))
		Ω(api.requestsTo(http.MethodPut, putPath("k1"))).To(BeEmpty())
		Ω(filepath.Join(cliDir, pki.CLICADir, pki.PostgresIntermediate)).NotTo(BeADirectory())
	})

	It("signs the pending requests with the postgres intermediate, which it creates once", func() {
		requests = apiv1.CertificateRequests{
			{UID: "k1", Request: csr(pki.PostgresServerName, "db1")},
			{UID: "k2", Request: csr(pki.PostgresServerName, "db2")},
		}
		out, _, err := api.run("pki", "sign", "--leaf-validity", "90d")
		Ω(err).NotTo(HaveOccurred())
		Ω(out).To(ContainSubstring("Created the intermediate postgres in " +
			filepath.Join(cliDir, pki.CLICADir, pki.PostgresIntermediate) + "\n"))
		Ω(out).To(MatchRegexp(`Signed the certificate of keeper k1: valid until \S+ \(serial [0-9a-f]+\)`))
		Ω(out).To(ContainSubstring("Signed the certificate of keeper k2"))

		puts := api.requestsTo(http.MethodPut, putPath("k1"))
		Ω(puts).To(HaveLen(1))
		var signed endpoints.SignedCertificate
		Ω(json.Unmarshal([]byte(puts[0].Body), &signed)).To(Succeed())
		Ω(signed.Request).To(Equal(requests[0].Request))
		block, _ := pem.Decode(signed.Chain)
		leaf, err := x509.ParseCertificate(block.Bytes)
		Ω(err).NotTo(HaveOccurred())
		Ω(leaf.PublicKey).To(Equal(&key.PublicKey))
		Ω(leaf.DNSNames).To(ConsistOf("db1"))
		Ω(leaf.Issuer.CommonName).To(Equal(pki.PostgresIntermediate))
		Ω(leaf.NotAfter).To(BeTemporally("~", time.Now().Add(90*24*time.Hour), time.Hour))
		Ω(signed.Root).To(Equal(mustReadFile(filepath.Join(cliDir, pki.CLICADir, "root.crt"))))
	})

	It("fails when the keeper made a new request in the meantime", func() {
		requests = apiv1.CertificateRequests{{UID: "k1", Request: csr(pki.PostgresServerName, "db1")}}
		putCode = http.StatusConflict
		_, errOut, err := api.run("pki", "sign")
		Ω(err).To(MatchError(ContainSubstring("not every certificate request was signed: 1 of 1 failed")))
		Ω(errOut).To(ContainSubstring("keeper k1: the keeper made a new request in the meantime: run this again"))
	})

	It("fails when the api doesn't take the certificate", func() {
		requests = apiv1.CertificateRequests{{UID: "k1", Request: csr(pki.PostgresServerName, "db1")}}
		putCode = http.StatusBadRequest
		_, errOut, err := api.run("pki", "sign")
		Ω(err).To(HaveOccurred())
		Ω(errOut).To(ContainSubstring("keeper k1: the api didn't take the certificate"))
	})

	It("doesn't sign a request for another name, and signs the rest", func() {
		requests = apiv1.CertificateRequests{
			{UID: "k1", Request: csr(pki.APIServerName, "db1")},
			{UID: "k2", Request: csr(pki.PostgresServerName, "db2")},
		}
		out, errOut, err := api.run("pki", "sign")
		Ω(err).To(MatchError(ContainSubstring("1 of 2 failed")))
		Ω(out).To(ContainSubstring(`Keeper k1 requested a certificate at`))
		Ω(out).To(ContainSubstring(`can't be signed: the certificate request is for "orion-api"`))
		Ω(out).To(ContainSubstring("Signed the certificate of keeper k2"))
		Ω(errOut).To(ContainSubstring("keeper k1: failed to sign the certificate request"))
	})

	It("checks the validities", func() {
		_, _, err := api.run("pki", "sign", "--leaf-validity", "soon")
		Ω(err).To(MatchError(ContainSubstring("--leaf-validity")))
		_, _, err = api.run("pki", "sign", "--intermediate-validity", "soon")
		Ω(err).To(MatchError(ContainSubstring("--intermediate-validity")))
	})

	It("fails when the api can't list the requests", func() {
		_, _, err := newFakeAPIWithTLS(api.server.TLS).run("pki", "sign")
		Ω(err).To(MatchError(ContainSubstring("failed to get the certificate requests")))
	})
})
