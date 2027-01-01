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

package pki_test

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
)

var _ = Describe("the certificates of etcd", func() {
	passphrase := []byte("etcd-test-passphrase")
	var (
		cliDir string
		outDir string
	)

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		cliDir = filepath.Join(dir, "cli")
		outDir = filepath.Join(dir, "out")
		_, err := pki.Init(pki.InitOptions{CLIDir: cliDir, APIDir: filepath.Join(dir, "api"),
			CAPassphrase: passphrase})
		Expect(err).NotTo(HaveOccurred())
	})

	options := func(name string, sans ...string) pki.IssueOptions {
		return pki.IssueOptions{CLIDir: cliDir, CAPassphrase: passphrase, Name: name, SANs: sans, OutDir: outDir}
	}
	pool := func(path string) (*x509.CertPool, []*x509.Certificate) {
		GinkgoHelper()
		p, certs, err := pki.LoadCertPool(path)
		Expect(err).NotTo(HaveOccurred())
		return p, certs
	}
	// verify verifies the certificate in file (followed by its chain) with the root and the usage, for name
	verify := func(file, name string, usage x509.ExtKeyUsage) error {
		GinkgoHelper()
		_, chain := pool(file)
		roots, _ := pool(filepath.Join(cliDir, pki.CLICAFile))
		intermediates := x509.NewCertPool()
		for _, c := range chain[1:] {
			intermediates.AddCert(c)
		}
		_, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, DNSName: name,
			KeyUsages: []x509.ExtKeyUsage{usage}})
		return err
	}

	Context("IssueEtcdServer", func() {
		It("issues a server certificate for the member, signed by the server intermediate", func() {
			issued, err := pki.IssueEtcdServer(options("etcd1", "etcd1.example.org", "10.0.0.11"))
			Expect(err).NotTo(HaveOccurred())
			Expect(issued.Certificate.Subject.CommonName).To(Equal(pki.EtcdServerName))
			Expect(issued.Certificate.Issuer.CommonName).To(Equal(pki.ServerIntermediate))
			Expect(issued.Certificate.DNSNames).To(ConsistOf("etcd1", "etcd1.example.org", "localhost"))
			Expect(issued.Certificate.IPAddresses).To(HaveLen(3), "expected 10.0.0.11, 127.0.0.1 and ::1")
			Expect(issued.Certificate.NotAfter).To(BeTemporally("~", time.Now().AddDate(1, 0, 0), 48*time.Hour))
			certFile := filepath.Join(outDir, pki.EtcdServerCertFile)
			for _, name := range []string{"etcd1", "etcd1.example.org", "localhost", "10.0.0.11"} {
				Expect(verify(certFile, name, x509.ExtKeyUsageServerAuth)).To(Succeed(), name)
			}
			Expect(verify(certFile, "", x509.ExtKeyUsageClientAuth)).To(Succeed(),
				"expected the certificate to work for the peer connections too")
			Expect(verify(certFile, "etcd2", x509.ExtKeyUsageServerAuth)).NotTo(Succeed())
		})

		It("writes the key pair, the etcd client intermediate and the root", func() {
			issued, err := pki.IssueEtcdServer(options("etcd1"))
			Expect(err).NotTo(HaveOccurred())
			Expect(issued.CreatedIntermediate).To(BeTrue())
			Expect(issued.Files).To(ConsistOf(
				filepath.Join(outDir, pki.EtcdServerCertFile), filepath.Join(outDir, pki.EtcdServerKeyFile),
				filepath.Join(outDir, pki.EtcdClientCAFile), filepath.Join(outDir, pki.EtcdRootFile)))
			_, err = tls.LoadX509KeyPair(filepath.Join(outDir, pki.EtcdServerCertFile),
				filepath.Join(outDir, pki.EtcdServerKeyFile))
			Expect(err).NotTo(HaveOccurred())
			info, err := os.Stat(filepath.Join(outDir, pki.EtcdServerKeyFile))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))
			_, clientCA := pool(filepath.Join(outDir, pki.EtcdClientCAFile))
			Expect(clientCA).To(HaveLen(1))
			Expect(clientCA[0].Subject.CommonName).To(Equal(pki.EtcdClientIntermediate))
			_, root := pool(filepath.Join(outDir, pki.EtcdRootFile))
			Expect(root[0].IsCA).To(BeTrue())
			Expect(root[0].CheckSignatureFrom(root[0])).To(Succeed(), "expected the root")
		})

		It("keeps a copy of the certificate in the cli directory", func() {
			issued, err := pki.IssueEtcdServer(options("etcd1"))
			Expect(err).NotTo(HaveOccurred())
			Expect(issued.Tracked).To(Equal(pki.TrackedFile(cliDir, pki.EtcdServer, "etcd1")))
			_, tracked := pool(issued.Tracked)
			Expect(tracked).To(HaveLen(1))
			Expect(tracked[0].Equal(issued.Certificate)).To(BeTrue())
			Expect(pki.IssuedFiles(cliDir)).To(ConsistOf(filepath.Join(pki.IssuedDir, pki.EtcdServer, "etcd1.crt")))
		})
	})

	Context("IssueEtcdClient", func() {
		It("issues a client certificate for the component, signed by the etcd client intermediate", func() {
			issued, err := pki.IssueEtcdClient(options("orion-keeper"))
			Expect(err).NotTo(HaveOccurred())
			Expect(issued.CreatedIntermediate).To(BeTrue())
			Expect(issued.Certificate.Subject.CommonName).To(Equal("orion-keeper"))
			Expect(issued.Certificate.Issuer.CommonName).To(Equal(pki.EtcdClientIntermediate))
			Expect(issued.Certificate.DNSNames).To(BeEmpty())
			certFile := filepath.Join(outDir, pki.EtcdClientCertFile)
			Expect(verify(certFile, "", x509.ExtKeyUsageClientAuth)).To(Succeed())
			Expect(verify(certFile, "", x509.ExtKeyUsageServerAuth)).NotTo(Succeed())
			_, err = tls.LoadX509KeyPair(certFile, filepath.Join(outDir, pki.EtcdClientKeyFile))
			Expect(err).NotTo(HaveOccurred())
			_, root := pool(filepath.Join(outDir, pki.EtcdRootFile))
			Expect(root[0].IsCA).To(BeTrue())
		})

		It("is accepted by etcd, but not by the api", func() {
			_, err := pki.IssueEtcdServer(pki.IssueOptions{CLIDir: cliDir, CAPassphrase: passphrase, Name: "etcd1",
				OutDir: filepath.Join(outDir, "server")})
			Expect(err).NotTo(HaveOccurred())
			issued, err := pki.IssueEtcdClient(options("orion-keeper"))
			Expect(err).NotTo(HaveOccurred())
			etcdClients, _ := pool(filepath.Join(outDir, "server", pki.EtcdClientCAFile))
			_, err = issued.Certificate.Verify(x509.VerifyOptions{Roots: etcdClients,
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
			Expect(err).NotTo(HaveOccurred())
			apiClients, _ := pool(filepath.Join(filepath.Dir(cliDir), "api", pki.APIClientCAFile))
			_, err = issued.Certificate.Verify(x509.VerifyOptions{Roots: apiClients,
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
			Expect(err).To(HaveOccurred())
		})

		It("creates the etcd client intermediate only once", func() {
			_, err := pki.IssueEtcdClient(options("orion-keeper"))
			Expect(err).NotTo(HaveOccurred())
			opts := options("orion-sentinel")
			opts.OutDir = filepath.Join(outDir, "sentinel")
			second, err := pki.IssueEtcdClient(opts)
			Expect(err).NotTo(HaveOccurred())
			Expect(second.CreatedIntermediate).To(BeFalse())
			Expect(second.Certificate.CheckSignatureFrom(etcdClientIntermediateIn(outDir))).To(Succeed())
			Expect(pki.IssuedFiles(cliDir)).To(ConsistOf(
				filepath.Join(pki.IssuedDir, pki.EtcdClient, "orion-keeper.crt"),
				filepath.Join(pki.IssuedDir, pki.EtcdClient, "orion-sentinel.crt")))
		})
	})

	Context("the checks", func() {
		It("refuses invalid names", func() {
			for _, name := range []string{"", "../etcd", "etcd/1", "-etcd", ".etcd"} {
				_, err := pki.IssueEtcdClient(options(name))
				Expect(err).To(HaveOccurred(), name)
			}
		})

		It("refuses names on a client certificate", func() {
			_, err := pki.IssueEtcdClient(options("orion-keeper", "keeper1"))
			Expect(err).To(HaveOccurred())
		})

		It("doesn't overwrite files, unless forced", func() {
			_, err := pki.IssueEtcdClient(options("orion-keeper"))
			Expect(err).NotTo(HaveOccurred())
			before, err := os.ReadFile(filepath.Join(outDir, pki.EtcdClientKeyFile))
			Expect(err).NotTo(HaveOccurred())
			_, err = pki.IssueEtcdClient(options("orion-keeper"))
			Expect(err).To(MatchError(ContainSubstring("--force")))
			after, err := os.ReadFile(filepath.Join(outDir, pki.EtcdClientKeyFile))
			Expect(err).NotTo(HaveOccurred())
			Expect(after).To(Equal(before))
			opts := options("orion-keeper")
			opts.Force = true
			_, err = pki.IssueEtcdClient(opts)
			Expect(err).NotTo(HaveOccurred())
			after, err = os.ReadFile(filepath.Join(outDir, pki.EtcdClientKeyFile))
			Expect(err).NotTo(HaveOccurred())
			Expect(after).NotTo(Equal(before))
		})

		It("needs the passphrase of the CA keys", func() {
			opts := options("orion-keeper")
			opts.CAPassphrase = []byte("the wrong passphrase")
			_, err := pki.IssueEtcdClient(opts)
			Expect(err).To(HaveOccurred())
			_, err = os.Stat(filepath.Join(outDir, pki.EtcdClientKeyFile))
			Expect(err).To(MatchError(os.ErrNotExist))
		})
	})
})

// etcdClientIntermediateIn returns the etcd client intermediate that follows the client certificate in its file in dir
func etcdClientIntermediateIn(dir string) *x509.Certificate {
	GinkgoHelper()
	_, chain, err := pki.LoadCertPool(filepath.Join(dir, pki.EtcdClientCertFile))
	Expect(err).NotTo(HaveOccurred())
	Expect(chain).To(HaveLen(2))
	return chain[1]
}
