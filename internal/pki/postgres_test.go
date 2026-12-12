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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
)

var _ = Describe("SignPostgresRequest", func() {
	passphrase := []byte("postgres-test-passphrase")
	var (
		opts pki.InitOptions
		key  *ecdsa.PrivateKey
	)

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		opts = pki.InitOptions{CLIDir: filepath.Join(dir, "cli"), APIDir: filepath.Join(dir, "api"),
			CAPassphrase: passphrase}
		_, err := pki.Init(opts)
		Expect(err).NotTo(HaveOccurred())
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Expect(err).NotTo(HaveOccurred())
	})

	request := func(cn string, dns []string, ips ...string) []byte {
		GinkgoHelper()
		template := &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}, DNSNames: dns}
		for _, ip := range ips {
			template.IPAddresses = append(template.IPAddresses, net.ParseIP(ip))
		}
		der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
		Expect(err).NotTo(HaveOccurred())
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	}
	sign := func(req []byte) (*pki.SignedPostgresRequest, error) {
		return pki.SignPostgresRequest(pki.SignPostgresRequestOptions{CLIDir: opts.CLIDir, CAPassphrase: passphrase,
			Request: req})
	}
	certsIn := func(data []byte) []*x509.Certificate {
		GinkgoHelper()
		var certs []*x509.Certificate
		for {
			var block *pem.Block
			block, data = pem.Decode(data)
			if block == nil {
				return certs
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			Expect(err).NotTo(HaveOccurred())
			certs = append(certs, cert)
		}
	}
	caFile := func(elem ...string) string {
		return filepath.Join(append([]string{opts.CLIDir, pki.CLICADir}, elem...)...)
	}

	It("creates the postgres intermediate once, and signs the key of the request for its names", func() {
		Expect(caFile(pki.PostgresIntermediate, "ca.crt")).NotTo(BeAnExistingFile())
		signed, err := sign(request(pki.PostgresServerName, []string{"db1", "localhost"}, "10.0.0.1", "127.0.0.1"))
		Expect(err).NotTo(HaveOccurred())
		Expect(signed.CreatedIntermediate).To(BeTrue())
		Expect(signed.SANs).To(Equal([]string{"db1", "localhost", "10.0.0.1", "127.0.0.1"}))
		Expect(caFile(pki.PostgresIntermediate, "ca.crt")).To(BeAnExistingFile())

		chain := certsIn(signed.Chain)
		Expect(chain).To(HaveLen(2))
		leaf, intermediate := chain[0], chain[1]
		Expect(leaf.Equal(signed.Certificate)).To(BeTrue())
		Expect(leaf.PublicKey).To(Equal(&key.PublicKey))
		Expect(leaf.Subject.CommonName).To(Equal(pki.PostgresServerName))
		Expect(leaf.ExtKeyUsage).To(ConsistOf(x509.ExtKeyUsageServerAuth))
		Expect(leaf.DNSNames).To(ConsistOf("db1", "localhost"))
		Expect(leaf.IPAddresses).To(HaveLen(2))
		Expect(intermediate.Subject.CommonName).To(Equal(pki.PostgresIntermediate))
		Expect(leaf.CheckSignatureFrom(intermediate)).To(Succeed())
		roots := certsIn(signed.Root)
		Expect(roots).To(HaveLen(1))
		Expect(intermediate.CheckSignatureFrom(roots[0])).To(Succeed())

		// not the server intermediate, which signs the api certificate
		server, err := pki.LoadIntermediate(opts.CLIDir, pki.ServerIntermediate, passphrase)
		Expect(err).NotTo(HaveOccurred())
		Expect(leaf.CheckSignatureFrom(server.Cert.X509())).NotTo(Succeed())

		again, err := sign(request(pki.PostgresServerName, []string{"db2"}))
		Expect(err).NotTo(HaveOccurred())
		Expect(again.CreatedIntermediate).To(BeFalse())
		Expect(certsIn(again.Chain)[1].Equal(intermediate)).To(BeTrue())
	})

	It("encrypts the key of the new intermediate with the passphrase", func() {
		_, err := sign(request(pki.PostgresServerName, []string{"db1"}))
		Expect(err).NotTo(HaveOccurred())
		_, err = pki.LoadIntermediate(opts.CLIDir, pki.PostgresIntermediate, []byte("wrong"))
		Expect(err).To(HaveOccurred())
	})

	DescribeTable("refuses",
		func(req func() []byte, want string) {
			_, err := sign(req())
			Expect(err).To(MatchError(ContainSubstring(want)))
		},
		Entry("a request for the api", func() []byte { return request(pki.APIServerName, []string{"db1"}) },
			`is for "orion-api"`),
		Entry("a request without names", func() []byte { return request(pki.PostgresServerName, nil) },
			"has no names"),
		Entry("no PEM", func() []byte { return []byte("junk") }, "no PEM encoded certificate request"),
	)

	It("needs the passphrase of the CA keys", func() {
		_, err := pki.SignPostgresRequest(pki.SignPostgresRequestOptions{CLIDir: opts.CLIDir,
			CAPassphrase: []byte("wrong"), Request: request(pki.PostgresServerName, []string{"db1"})})
		Expect(err).To(HaveOccurred())
		Expect(caFile(pki.PostgresIntermediate, "ca.crt")).NotTo(BeAnExistingFile())
	})

	It("needs the root of the CA", func() {
		Expect(os.Remove(caFile("root.key"))).To(Succeed())
		_, err := sign(request(pki.PostgresServerName, []string{"db1"}))
		Expect(err).To(MatchError(ContainSubstring("the root is not in")))
	})
})
