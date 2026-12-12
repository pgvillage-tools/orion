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

var _ = Describe("SignJoinRequest", func() {
	passphrase := []byte("join-test-passphrase")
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
	sign := func(req []byte, sans ...string) (*pki.JoinMaterial, error) {
		return pki.SignJoinRequest(pki.SignJoinRequestOptions{CLIDir: opts.CLIDir, CAPassphrase: passphrase,
			Request: req, APISANs: sans})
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

	It("signs the key of the request with the server intermediate, for its names and the extra ones", func() {
		material, err := sign(request(pki.APIServerName, []string{"api2"}, "10.0.0.2"), "api2.example.org",
			"10.0.0.2")
		Expect(err).NotTo(HaveOccurred())
		Expect(material.SANs).To(Equal([]string{"api2", "10.0.0.2", "api2.example.org"}))

		chain := certsIn(material.Chain)
		Expect(chain).To(HaveLen(2))
		leaf, intermediate := chain[0], chain[1]
		Expect(leaf.Equal(material.Certificate)).To(BeTrue())
		Expect(leaf.PublicKey).To(Equal(&key.PublicKey))
		Expect(leaf.Subject.CommonName).To(Equal(pki.APIServerName))
		Expect(leaf.DNSNames).To(ConsistOf("api2", "api2.example.org"))
		Expect(leaf.ExtKeyUsage).To(ContainElement(x509.ExtKeyUsageServerAuth))
		Expect(leaf.CheckSignatureFrom(intermediate)).To(Succeed())

		roots := certsIn(material.Root)
		Expect(roots).To(HaveLen(1))
		Expect(intermediate.CheckSignatureFrom(roots[0])).To(Succeed())
		Expect(os.ReadFile(caFile("root.crt"))).To(Equal(material.Root))
		Expect(os.ReadFile(caFile(pki.APIClientIntermediate, "ca.crt"))).To(Equal(material.ClientCA))
	})

	It("adds the previous api client intermediate while it is valid", func() {
		previous, err := os.ReadFile(caFile(pki.APIClientIntermediate, "ca.crt"))
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(caFile(pki.APIClientIntermediate, pki.PreviousIntermediateFile), previous, 0o600)).
			To(Succeed())
		material, err := sign(request(pki.APIServerName, []string{"api2"}))
		Expect(err).NotTo(HaveOccurred())
		Expect(certsIn(material.ClientCA)).To(HaveLen(2))
	})

	DescribeTable("refuses",
		func(change func() ([]byte, []string), want string) {
			req, sans := change()
			_, err := sign(req, sans...)
			Expect(err).To(MatchError(ContainSubstring(want)))
		},
		Entry("a request for another name", func() ([]byte, []string) {
			return request("someone-else", []string{"api2"}), nil
		}, `is for "someone-else"`),
		Entry("a request without names", func() ([]byte, []string) {
			return request(pki.APIServerName, nil), nil
		}, "has no names"),
		Entry("no PEM", func() ([]byte, []string) { return []byte("junk"), nil }, "no PEM encoded certificate request"),
	)

	It("needs the passphrase of the CA keys", func() {
		_, err := pki.SignJoinRequest(pki.SignJoinRequestOptions{CLIDir: opts.CLIDir, CAPassphrase: []byte("wrong"),
			Request: request(pki.APIServerName, []string{"api2"})})
		Expect(err).To(HaveOccurred())
	})

	It("needs the root of the CA", func() {
		Expect(os.Remove(caFile("root.crt"))).To(Succeed())
		_, err := sign(request(pki.APIServerName, []string{"api2"}))
		Expect(err).To(MatchError(ContainSubstring("the root is not in")))
	})

	It("writes the files of an api that joined", func() {
		dir := filepath.Join(GinkgoT().TempDir(), "api2")
		Expect(pki.WriteJoinedAPIFiles(dir, []byte("chain"), []byte("key"), []byte("ca"))).To(Succeed())
		files := pki.APIFiles(dir)
		Expect(os.ReadFile(files.CertFile)).To(Equal([]byte("chain")))
		Expect(os.ReadFile(files.CAFile)).To(Equal([]byte("ca")))
		info, err := os.Stat(files.KeyFile)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))
	})
})
