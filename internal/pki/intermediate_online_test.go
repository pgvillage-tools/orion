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

package pki_test

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/pgvillage-tools/orion/internal/pki"
	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

var _ = Describe("an intermediate for the online renewal", func() {
	passphrase := []byte("online-test-passphrase")
	var opts pki.InitOptions

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		opts = pki.InitOptions{
			CLIDir: filepath.Join(dir, "cli"), APIDir: filepath.Join(dir, "api"), CAPassphrase: passphrase,
		}
		_, err := pki.Init(opts)
		Ω(err).NotTo(HaveOccurred())
	})
	caFile := func(elem ...string) string {
		return filepath.Join(append([]string{opts.CLIDir, pki.CLICADir}, elem...)...)
	}
	certOf := func(path string) *x509.Certificate {
		_, certs, err := pki.LoadCertPool(path)
		Ω(err).NotTo(HaveOccurred())
		return certs[0]
	}
	prepare := func(name string) *pki.PreparedIntermediate {
		prepared, err := pki.PrepareIntermediate(pki.RenewIntermediateOptions{
			CLIDir: opts.CLIDir, Name: name, CAPassphrase: passphrase, Expiry: 2 * oriontls.Year,
		})
		Ω(err).NotTo(HaveOccurred())
		return prepared
	}

	It("is only stored with Store", func() {
		before, err := os.ReadFile(caFile(pki.ServerIntermediate, "ca.crt"))
		Ω(err).NotTo(HaveOccurred())
		prepared := prepare(pki.ServerIntermediate)
		after, err := os.ReadFile(caFile(pki.ServerIntermediate, "ca.crt"))
		Ω(err).NotTo(HaveOccurred())
		Ω(after).To(Equal(before))
		Ω(caFile(pki.ServerIntermediate, pki.PreviousIntermediateFile)).NotTo(BeAnExistingFile())
		Ω(prepared.RootPEM).To(Equal(mustRead(caFile("root.crt"))))

		Ω(prepared.Store()).To(Succeed())
		Ω(mustRead(caFile(pki.ServerIntermediate, "ca.crt"))).To(Equal(prepared.Renewed.Cert.PEM))
		Ω(mustRead(caFile(pki.ServerIntermediate, pki.PreviousIntermediateFile))).To(Equal(before))
		// the new key is encrypted with the passphrase, like the current one
		stored, err := pki.LoadIntermediate(opts.CLIDir, pki.ServerIntermediate, passphrase)
		Ω(err).NotTo(HaveOccurred())
		Ω(stored.Cert.X509().Equal(prepared.Result.Renewed)).To(BeTrue())
	})

	It("signs the certificate of the api before it is stored", func() {
		prepared := prepare(pki.ServerIntermediate)
		csrKey := oriontls.PrivateKey{Algorithm: oriontls.DefaultKeyAlgorithm}
		Ω(csrKey.Generate()).To(Succeed())
		der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
			Subject: pkix.Name{CommonName: pki.APIServerName},
		}, csrKey.Signer())
		Ω(err).NotTo(HaveOccurred())
		signed, err := pki.SignAPIRequest(pki.SignAPIRequestOptions{
			CLIDir: opts.CLIDir, CAPassphrase: passphrase, LeafExpiry: 90 * oriontls.Day,
			Request:      pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}),
			Current:      certOf(pki.APIFiles(opts.APIDir).CertFile),
			Intermediate: &prepared.Renewed,
		})
		Ω(err).NotTo(HaveOccurred())
		Ω(signed.Renewed.CheckSignatureFrom(prepared.Result.Renewed)).To(Succeed())
		Ω(signed.Chain).To(HaveSuffix(string(prepared.Renewed.Cert.PEM)))
	})

	Describe("CheckNewIntermediate", func() {
		var (
			root, current *x509.Certificate
			prepared      *pki.PreparedIntermediate
		)
		BeforeEach(func() {
			root = certOf(caFile("root.crt"))
			current = certOf(caFile(pki.APIClientIntermediate, "ca.crt"))
			prepared = prepare(pki.APIClientIntermediate)
		})

		It("accepts a new intermediate of the same root, with the same name", func() {
			Ω(pki.CheckNewIntermediate(root, current, prepared.Result.Renewed, time.Now())).To(Succeed())
		})
		It("refuses a root that didn't sign the current intermediate", func() {
			dir := GinkgoT().TempDir()
			other := pki.InitOptions{CLIDir: filepath.Join(dir, "cli"), APIDir: filepath.Join(dir, "api")}
			_, err := pki.Init(other)
			Ω(err).NotTo(HaveOccurred())
			otherRoot := certOf(filepath.Join(other.CLIDir, pki.CLICADir, "root.crt"))
			otherNew, err := pki.PrepareIntermediate(pki.RenewIntermediateOptions{
				CLIDir: other.CLIDir, Name: pki.APIClientIntermediate, Expiry: oriontls.Year,
			})
			Ω(err).NotTo(HaveOccurred())
			Ω(pki.CheckNewIntermediate(otherRoot, current, otherNew.Result.Renewed, time.Now())).To(
				MatchError(ContainSubstring(`didn't sign the intermediate "api-clients" the api has`)))
		})
		It("refuses an intermediate with another name", func() {
			server := certOf(caFile(pki.ServerIntermediate, "ca.crt"))
			Ω(pki.CheckNewIntermediate(root, current, server, time.Now())).To(
				MatchError(ContainSubstring(`the new intermediate is "server", not "api-clients"`)))
		})
		It("refuses a certificate that is not a CA", func() {
			cli := certOf(pki.CLIFiles(opts.CLIDir).CertFile)
			Ω(pki.CheckNewIntermediate(root, current, cli, time.Now())).To(
				MatchError(ContainSubstring("didn't sign the new intermediate")))
		})
		It("refuses an intermediate that isn't valid yet or anymore", func() {
			Ω(pki.CheckNewIntermediate(root, current, prepared.Result.Renewed,
				time.Now().Add(3*oriontls.Year))).To(MatchError(ContainSubstring("is valid from")))
		})
	})
})

func mustRead(path string) []byte {
	data, err := os.ReadFile(path)
	Ω(err).NotTo(HaveOccurred())
	return data
}
