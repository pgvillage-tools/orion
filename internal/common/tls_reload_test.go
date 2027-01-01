// Copyright 2027 PgVillage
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

package common_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/common"
)

var _ = Describe("the client certificate of NewTLSConfig", func() {
	var certFile, keyFile string
	// writeKeyPair writes a new self-signed key pair with common name cn, with a modification time of at, and
	// returns the certificate
	writeKeyPair := func(cn string, at time.Time) []byte {
		GinkgoHelper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Expect(err).NotTo(HaveOccurred())
		template := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour),
			NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		Expect(err).NotTo(HaveOccurred())
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			0o600)).To(Succeed())
		Expect(os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
			0o600)).To(Succeed())
		for _, f := range []string{certFile, keyFile} {
			Expect(os.Chtimes(f, at, at)).To(Succeed())
		}
		return der
	}
	clientCert := func(config *tls.Config) []byte {
		GinkgoHelper()
		Expect(config.GetClientCertificate).NotTo(BeNil())
		cert, err := config.GetClientCertificate(&tls.CertificateRequestInfo{})
		Expect(err).NotTo(HaveOccurred())
		return cert.Certificate[0]
	}

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	})

	It("loads the key pair again when the files change", func() {
		start := time.Now().Add(-time.Hour)
		first := writeKeyPair("first", start)
		config, err := common.NewTLSConfig(certFile, keyFile, "", false)
		Expect(err).NotTo(HaveOccurred())
		Expect(config.Certificates).To(HaveLen(1))
		Expect(clientCert(config)).To(Equal(first))
		Expect(clientCert(config)).To(Equal(first), "expected the same key pair while the files don't change")

		second := writeKeyPair("second", start.Add(time.Minute))
		Expect(clientCert(config)).To(Equal(second))
	})

	It("keeps the key pair it has while the files can't be loaded", func() {
		start := time.Now().Add(-time.Hour)
		first := writeKeyPair("first", start)
		config, err := common.NewTLSConfig(certFile, keyFile, "", false)
		Expect(err).NotTo(HaveOccurred())

		// a new certificate, with the key not written yet
		writeKeyPair("second", start.Add(time.Minute))
		Expect(os.WriteFile(keyFile, []byte("not yet"), 0o600)).To(Succeed())
		Expect(clientCert(config)).To(Equal(first))

		third := writeKeyPair("third", start.Add(2*time.Minute))
		Expect(clientCert(config)).To(Equal(third))
	})
})
