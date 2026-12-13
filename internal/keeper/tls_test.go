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

package keeper

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cluster "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/common"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/pki"
	pg "github.com/pgvillage-tools/orion/internal/postgresql"
)

// tlsStore is a fakeStore that also holds certificate requests
type tlsStore struct {
	*fakeStore
	requests map[string]*cluster.CertificateRequest
	puts     int
}

func (s *tlsStore) PutCertificateRequest(_ context.Context, req *cluster.CertificateRequest) error {
	if s.err != nil {
		return s.err
	}
	copied := *req
	s.requests[req.UID] = &copied
	s.puts++
	return nil
}

func (s *tlsStore) GetCertificateRequest(_ context.Context, uid string) (*cluster.CertificateRequest,
	*consensus.KVPair, error) {
	if s.err != nil {
		return nil, nil, s.err
	}
	req, ok := s.requests[uid]
	if !ok {
		return nil, nil, nil
	}
	copied := *req
	return &copied, &consensus.KVPair{}, nil
}

func (s *tlsStore) GetCertificateRequests(context.Context) (cluster.CertificateRequests, error) {
	return nil, nil
}

func (s *tlsStore) AtomicPutCertificateRequest(ctx context.Context, req *cluster.CertificateRequest,
	_ *consensus.KVPair) error {
	return s.PutCertificateRequest(ctx, req)
}

var _ = Describe("the certificate of PostgreSQL", func() {
	passphrase := []byte("keeper-tls-passphrase")
	var (
		ctx    context.Context
		p      *PostgresKeeper
		f      *fakePG
		store  *tlsStore
		cliDir string
		now    time.Time
	)

	BeforeEach(func() {
		ctx = quietCtx()
		now = time.Now()
		var s *fakeStore
		p, f, s = smKeeper(GinkgoTB())
		p.cfg.PGTLS = true
		p.dataDir = p.cfg.DataDir
		store = &tlsStore{fakeStore: s, requests: map[string]*cluster.CertificateRequest{}}
		p.e = store

		origHostname, origAddrs, origLookup := hostname, interfaceAddrs, lookupCNAME
		DeferCleanup(func() { hostname, interfaceAddrs, lookupCNAME = origHostname, origAddrs, origLookup })
		hostname = func() (string, error) { return "db1", nil }
		lookupCNAME = func(context.Context, string) (string, error) { return "db1.example.org.", nil }
		interfaceAddrs = func() ([]net.Addr, error) {
			return []net.Addr{
				&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
				&net.IPNet{IP: net.ParseIP("10.0.0.5"), Mask: net.CIDRMask(24, 32)},
				&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
			}, nil
		}

		cliDir = filepath.Join(GinkgoT().TempDir(), "cli")
		_, err := pki.Init(pki.InitOptions{CLIDir: cliDir, APIDir: filepath.Join(GinkgoT().TempDir(), "api"),
			CAPassphrase: passphrase})
		Expect(err).NotTo(HaveOccurred())
	})

	// sign signs the pending request of the keeper in the store, like orion-cli pki sign
	sign := func(validity time.Duration) {
		GinkgoHelper()
		req := store.requests[testKeeperUID]
		Expect(req).NotTo(BeNil())
		signed, err := pki.SignPostgresRequest(pki.SignPostgresRequestOptions{CLIDir: cliDir,
			CAPassphrase: passphrase, Request: req.Request, LeafExpiry: validity})
		Expect(err).NotTo(HaveOccurred())
		req.Chain, req.Root = signed.Chain, signed.Root
	}
	// install requests, signs and installs a certificate
	install := func(validity time.Duration) {
		GinkgoHelper()
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		sign(validity)
		Expect(p.updateCertificate(ctx, nil, now)).To(BeTrue())
	}
	requestNames := func() []string {
		GinkgoHelper()
		_, names, err := pki.ParsePostgresRequest(store.requests[testKeeperUID].Request)
		Expect(err).NotTo(HaveOccurred())
		return names
	}

	It("detects the names of the host, its addresses and the extra names", func() {
		Expect(p.detectNames(ctx, []string{"vip.example.org", "10.0.0.100", "db1", "db_2", "*"})).To(Equal([]string{
			"db1", "db1.example.org", "localhost", "127.0.0.1", "::1", "10.0.0.5", "10.0.0.1",
			"vip.example.org", "10.0.0.100",
		}))
	})

	It("is not managed without --pg-tls, or with a store without certificate requests", func() {
		p.cfg.PGTLS = false
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(BeZero())
		Expect(p.waitsForCertificate()).To(BeFalse())
		p.cfg.PGTLS = true
		p.e = store.fakeStore
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(p.waitsForCertificate()).To(BeFalse())
		Expect(p.tlsParameters()).To(BeNil())
	})

	It("requests a certificate once, and installs it when it is signed", func() {
		Expect(p.waitsForCertificate()).To(BeTrue())
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(Equal(1))
		Expect(requestNames()).To(ContainElements("db1", "db1.example.org", "10.0.0.5"))
		info, err := os.Stat(p.tlsFile(tlsRequestKeyFile))
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))
		key := p.requestKey()

		// pending: no new request
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(Equal(1))

		sign(0)
		Expect(p.updateCertificate(ctx, nil, now)).To(BeTrue())
		Expect(p.tlsFile(tlsRequestKeyFile)).NotTo(BeAnExistingFile())
		cert := p.currentCertificate()
		Expect(cert).NotTo(BeNil())
		Expect(sameKey(key, cert.PublicKey)).To(BeTrue())
		pair, err := os.ReadFile(p.tlsFile(tlsKeyFile))
		Expect(err).NotTo(HaveOccurred())
		block, _ := pem.Decode(pair)
		installed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		Expect(err).NotTo(HaveOccurred())
		Expect(installed).To(Equal(key))
		Expect(p.waitsForCertificate()).To(BeFalse())
		Expect(p.tlsParameters()).To(Equal(common.Parameters{
			"ssl": "on", "ssl_cert_file": p.tlsFile(tlsCertFile), "ssl_key_file": p.tlsFile(tlsKeyFile),
			"ssl_ca_file": p.tlsFile(tlsRootFile),
		}))

		// up to date: nothing to do
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(Equal(1))
	})

	It("requests a new certificate when a name is missing, and keeps the current one until then", func() {
		install(0)
		current := p.currentCertificate()
		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeFalse())
		Expect(store.puts).To(Equal(2))
		Expect(requestNames()).To(ContainElement("vip.example.org"))
		Expect(p.currentCertificate().Equal(current)).To(BeTrue())
		Expect(p.tlsParameters()).NotTo(BeNil())
	})

	It("doesn't request a new certificate when a name is gone", func() {
		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeFalse())
		sign(0)
		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeTrue())
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(Equal(1))
	})

	It("requests a new certificate at 2/3 of its validity", func() {
		install(90 * 24 * time.Hour)
		Expect(p.updateCertificate(ctx, nil, now.Add(59*24*time.Hour))).To(BeFalse())
		Expect(store.puts).To(Equal(1))
		Expect(p.updateCertificate(ctx, nil, now.Add(61*24*time.Hour))).To(BeFalse())
		Expect(store.puts).To(Equal(2))
	})

	It("installs a signed certificate that lacks a name it needs now, and then requests one with it", func() {
		// e.g. a proxy published its address between the request and pki sign: PostgreSQL mustn't wait for
		// another pki sign, it starts with the names it has
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		sign(0)
		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeTrue())
		Expect(p.currentCertificate()).NotTo(BeNil())
		Expect(store.puts).To(Equal(1))

		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeFalse())
		Expect(store.puts).To(Equal(2))
		Expect(requestNames()).To(ContainElement("vip.example.org"))
	})

	It("requests again when the pending request lacks a name it needs now", func() {
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(p.updateCertificate(ctx, []string{"vip.example.org"}, now)).To(BeFalse())
		Expect(store.puts).To(Equal(2))
		Expect(requestNames()).To(ContainElement("vip.example.org"))
	})

	It("refuses a certificate for another key, and requests again", func() {
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		sign(0)
		other := *store.requests[testKeeperUID]
		Expect(os.Remove(p.tlsFile(tlsRequestKeyFile))).To(Succeed())
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		// a new key and request; put the old signed certificate back, for the old key
		store.requests[testKeeperUID].Chain, store.requests[testKeeperUID].Root = other.Chain, other.Root
		Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
		Expect(store.puts).To(Equal(3))
		Expect(p.currentCertificate()).To(BeNil())
	})

	It("returns the errors of the store", func() {
		store.err = errFake
		_, err := p.updateCertificate(ctx, nil, now)
		Expect(err).To(MatchError(ContainSubstring("failed to get the certificate request")))
	})

	It("reloads a running PostgreSQL for a new certificate, with the extra names of the spec", func() {
		db := smDB("db1", common.RolePrimary, cluster.NewDB)
		store.cd = smClusterData(db)
		store.cd.Cluster.Spec.PGTLSNames = []string{"vip.example.org"}
		f.started = true
		p.updateCertificateAndReload(ctx)
		Expect(requestNames()).To(ContainElement("vip.example.org"))
		Expect(f.called("Reload")).To(BeFalse())
		sign(0)
		p.updateCertificateAndReload(ctx)
		Expect(p.currentCertificate()).NotTo(BeNil())
		Expect(f.called("Reload")).To(BeTrue())
	})

	Context("the state machine", func() {
		BeforeEach(func() {
			db := smDB("db1", common.RolePrimary, cluster.NewDB)
			store.cd = smClusterData(db)
		})
		It("doesn't start PostgreSQL without a certificate", func() {
			p.postgresKeeperSM(ctx)
			Expect(f.called("SetHba")).To(BeFalse(), "calls %v", f.calls)
			Expect(f.started).To(BeFalse())
			Expect(p.noCertificate.active).To(BeTrue())

			// once it has one, it goes on
			Expect(p.updateCertificate(ctx, nil, now)).To(BeFalse())
			sign(0)
			Expect(p.updateCertificate(ctx, nil, now)).To(BeTrue())
			p.postgresKeeperSM(ctx)
			Expect(f.called("SetHba")).To(BeTrue(), "calls %v", f.calls)
			Expect(p.noCertificate.active).To(BeFalse())
		})
		It("doesn't start PostgreSQL without a certificate before it has a data directory", func() {
			// pg_ctl status can't read a data directory that isn't there
			f.errs["IsStarted"] = errFake
			p.postgresKeeperSM(ctx)
			Expect(f.called("SetHba")).To(BeFalse(), "calls %v", f.calls)
			Expect(f.started).To(BeFalse())
		})
		It("starts PostgreSQL without a certificate with --pg-start-without-tls", func() {
			p.cfg.PGStartWithoutTLS = true
			p.postgresKeeperSM(ctx)
			Expect(f.called("SetHba")).To(BeTrue(), "calls %v", f.calls)
		})
		It("keeps managing a running PostgreSQL without a certificate", func() {
			f.started = true
			p.postgresKeeperSM(ctx)
			Expect(f.called("SetHba")).To(BeTrue(), "calls %v", f.calls)
		})
	})

	Context("the connections to the primary", func() {
		db := &cluster.DB{UID: "db2"}
		followed := &cluster.DB{UID: "db1", Status: cluster.DBStatus{ListenAddress: "10.0.0.1", Port: "5432"}}
		connParams := func() []pg.ConnParams {
			return []pg.ConnParams{p.getReplConnParams(db, followed), p.getSUConnParams(db, followed)}
		}
		expectSSL := func(mode, rootCert string) {
			GinkgoHelper()
			for _, cp := range connParams() {
				Expect(cp.Get(pg.ConnParamKeySSLMode)).To(Equal(mode))
				Expect(cp.Get(pg.ConnParamKeySSLRootCert)).To(Equal(rootCert))
			}
		}
		It("prefer TLS without a certificate", func() {
			expectSSL("prefer", "")
		})
		It("verify the primary with the root of Orion with a certificate", func() {
			install(0)
			expectSSL("verify-full", p.tlsFile(tlsRootFile))
		})
		It("keep the sslmode of --pg-repl-ssl-mode", func() {
			install(0)
			p.pgReplSslMode = "require"
			expectSSL("require", "")
			p.pgReplSslMode = "verify-ca"
			expectSSL("verify-ca", p.tlsFile(tlsRootFile))
		})
		It("leave the root to libpq with --pg-tls=false", func() {
			install(0)
			p.cfg.PGTLS = false
			expectSSL("prefer", "")
			p.pgReplSslMode = "verify-full"
			expectSSL("verify-full", "")
		})
	})

	It("adds the names of the spec and the addresses of the proxies", func() {
		store.cd = smClusterData(smDB("db1", common.RolePrimary, cluster.NewDB))
		store.cd.Cluster.Spec.PGTLSNames = []string{"db.example.org"}
		store.proxies = cluster.ProxiesInfo{
			"p2": {UID: "p2", Addresses: []string{"proxy2.example.org", "10.0.0.20"}},
			"p1": {UID: "p1", Addresses: []string{"proxy1.example.org"}},
			"p3": {UID: "p3"},
		}
		Expect(p.extraNames(ctx)).To(Equal([]string{"db.example.org", "proxy1.example.org", "proxy2.example.org",
			"10.0.0.20"}))

		p.updateCertificateAndReload(ctx)
		Expect(requestNames()).To(ContainElements("db.example.org", "proxy1.example.org", "proxy2.example.org",
			"10.0.0.20"))
	})

	Context("the pg_hba entries of the keeper", func() {
		var db *cluster.DB
		BeforeEach(func() {
			db = smDB("db1", common.RolePrimary, cluster.NewDB)
			store.cd = smClusterData(db)
			p.pgSUConnType, p.pgReplConnType = "", ""
		})
		remote := func() []string {
			var entries []string
			for _, e := range p.generateHBA(ctx, store.cd, db, false) {
				if !strings.HasPrefix(e, "local ") {
					entries = append(entries, e)
				}
			}
			return entries
		}
		It("use host without a certificate", func() {
			Expect(remote()).NotTo(BeEmpty())
			Expect(remote()).To(HaveEach(HavePrefix("host ")))
		})
		It("use hostssl with a certificate", func() {
			install(0)
			Expect(remote()).NotTo(BeEmpty())
			Expect(remote()).To(HaveEach(HavePrefix("hostssl ")))
		})
		It("keep the connection types of the flags", func() {
			install(0)
			p.pgSUConnType, p.pgReplConnType = connTypeHost, connTypeHostNoSsl
			Expect(remote()).To(ContainElements(HavePrefix("host all"), HavePrefix("hostnossl replication")))
		})
		It("use host with --pg-tls=false", func() {
			install(0)
			p.cfg.PGTLS = false
			Expect(remote()).To(HaveEach(HavePrefix("host ")))
		})
	})

	DescribeTable("renewReason",
		func(names []string, at time.Duration, want string) {
			cert := &x509.Certificate{NotBefore: now, NotAfter: now.Add(90 * time.Hour), DNSNames: []string{"db1"},
				IPAddresses: []net.IP{net.ParseIP("10.0.0.5")}}
			Expect(renewReason(cert, names, now.Add(at))).To(ContainSubstring(want))
		},
		Entry("up to date", []string{"db1", "10.0.0.5"}, time.Hour, ""),
		Entry("a missing name", []string{"db1", "db2"}, time.Hour, "missing names: db2"),
		Entry("near its expiry", []string{"db1"}, 61*time.Hour, "it expires at"),
	)

	It("has no reason without names when there is no certificate", func() {
		Expect(renewReason(nil, nil, now)).To(Equal("no certificate"))
	})
})
