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

package cli_test

import (
	"context"
	"net/http"
	"path"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
	"github.com/pgvillage-tools/orion/tests/helpers"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

// The certificates of PostgreSQL (#326): every keeper makes its key and a certificate request, and waits with
// PostgreSQL until orion-cli pki sign signed it. Then PostgreSQL serves TLS with a certificate of the PKI of the
// cluster, which clients verify with its root; a new name in the spec gets a new certificate, without a restart.
var _ = Describe("the certificates of PostgreSQL", Ordered, func() {
	tc := helpers.WithOwnStore()

	// pendingNames returns the names of the pending certificate requests, by keeper
	pendingNames := func(g Gomega) map[string][]string {
		requests, _, err := tc.APIClient.GetCertificateRequests()
		g.Ω(err).NotTo(HaveOccurred())
		names := map[string][]string{}
		for _, req := range requests {
			if req.Pending() {
				_, sans, parseErr := pki.ParsePostgresRequest(req.Request)
				g.Ω(parseErr).NotTo(HaveOccurred())
				names[req.UID] = sans
			}
		}
		return names
	}
	// verified connects to keeper i with TLS, verifying its certificate with the root of the cluster for localhost
	verified := func(ctx context.Context, i int) helpers.PgConnParams {
		return tc.KeeperConn(ctx, i).SetParam("sslmode", "verify-full").SetParam("sslrootcert", tc.PKIRootFile())
	}
	startTime := func(ctx context.Context, i int) string {
		GinkgoHelper()
		started, err := helpers.PgQueryString(ctx, tc.KeeperConn(ctx, i), "select pg_postmaster_start_time()::text")
		Ω(err).NotTo(HaveOccurred())
		return started
	}
	var started []string

	It("starts keepers that request a certificate and wait for it", func(ctx context.Context) {
		tc.PKIInit(ctx)
		tc.RunAPI(ctx)
		spec := helpers.DefaultSpec()
		spec.PGTLSNames = []string{"orion-db.example.org"}
		code, err := tc.APIClient.PostCluster(spec)
		Ω(err).NotTo(HaveOccurred())
		Ω(code).To(Equal(http.StatusCreated))
		tc.KeeperTLS = true
		tc.StartMembers(ctx, 2)

		Eventually(func(g Gomega) {
			names := pendingNames(g)
			g.Ω(names).To(HaveLen(2))
			for uid, sans := range names {
				g.Ω(sans).To(ContainElements("localhost", "127.0.0.1", "orion-db.example.org"), "keeper %s", uid)
			}
		}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(helpers.PollInterval).Should(Succeed())
		// no PostgreSQL yet
		Consistently(func() error { return helpers.PgPing(ctx, tc.KeeperConn(ctx, 0)) }).WithContext(ctx).
			WithTimeout(5 * time.Second).WithPolling(time.Second).ShouldNot(Succeed())
	})

	It("lists the requests with pki sign --dry-run, and signs them with pki sign", func(ctx context.Context) {
		out, code := tc.SignCertificates(ctx, "--dry-run")
		Ω(code).To(Equal(0), out)
		Ω(out).To(MatchRegexp(`Keeper \S+ requested a certificate at \S+ for: .*orion-db\.example\.org`))
		Ω(out).NotTo(ContainSubstring("Signed"))

		out, code = tc.SignCertificates(ctx)
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("Created the intermediate postgres"))
		Ω(out).To(MatchRegexp(`(?s)Signed the certificate of keeper .*Signed the certificate of keeper`))
		Eventually(pendingNames).WithContext(ctx).WithTimeout(time.Minute).Should(BeEmpty())
	})

	It("runs the cluster with TLS, verified with the root of the cluster", func(ctx context.Context) {
		tc.WaitForConverged(2)
		tc.StartProxy(ctx)
		for i := range tc.Keepers {
			Eventually(func() error { return helpers.PgPing(ctx, verified(ctx, i)) }).WithContext(ctx).
				WithTimeout(helpers.PrimaryTimeout).WithPolling(helpers.PollInterval).Should(Succeed(), "keeper %d", i)
			ssl, err := helpers.PgQueryString(ctx, verified(ctx, i), "show ssl")
			Ω(err).NotTo(HaveOccurred())
			Ω(ssl).To(Equal("on"))
			// the entries of the keeper only accept TLS
			Eventually(func(g Gomega) {
				types, err := helpers.PgQueryString(ctx, verified(ctx, i),
					"select string_agg(distinct type, ',') from pg_hba_file_rules where type like 'host%'")
				g.Ω(err).NotTo(HaveOccurred())
				g.Ω(types).To(Equal("hostssl"))
			}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(helpers.PollInterval).Should(Succeed(), "keeper %d", i)
			started = append(started, startTime(ctx, i))
		}
		// the standby replicates over TLS, and verified the certificate of the primary with the root of the cluster
		Eventually(func(g Gomega) {
			var sslReplicas int
			var conninfos []string
			for i := range tc.Keepers {
				n, err := helpers.PgQueryInt(ctx, verified(ctx, i),
					"select count(*) from pg_stat_replication join pg_stat_ssl using (pid) where ssl")
				g.Ω(err).NotTo(HaveOccurred())
				sslReplicas += n
				conninfo, err := helpers.PgQueryString(ctx, verified(ctx, i),
					"select coalesce((select conninfo from pg_stat_wal_receiver), '')")
				g.Ω(err).NotTo(HaveOccurred())
				if conninfo != "" {
					conninfos = append(conninfos, conninfo)
				}
			}
			g.Ω(sslReplicas).To(Equal(1))
			g.Ω(conninfos).To(HaveExactElements(ContainSubstring("sslmode=verify-full")))
		}).WithContext(ctx).WithTimeout(helpers.PrimaryTimeout).WithPolling(helpers.PollInterval).Should(Succeed())
		Eventually(func() error {
			return helpers.PgPing(ctx, tc.ProxyConn(ctx).SetParam("sslmode", "verify-full").
				SetParam("sslrootcert", tc.PKIRootFile()))
		}).WithContext(ctx).WithTimeout(helpers.PrimaryTimeout).WithPolling(helpers.PollInterval).Should(Succeed())
	})

	It("gets a certificate with a new name of the spec, without a restart", func(ctx context.Context) {
		out, code := tc.CLI(ctx, "update", "--patch", `{"pgTLSNames": ["orion-db.example.org", "vip.example.org"]}`)
		Ω(code).To(Equal(0), out)
		Eventually(func(g Gomega) {
			names := pendingNames(g)
			g.Ω(names).To(HaveLen(2))
			for _, sans := range names {
				// and the address the proxy advertises, since it started
				g.Ω(sans).To(ContainElements("vip.example.org", "proxy"))
			}
		}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(helpers.PollInterval).Should(Succeed())
		// the current certificate stays until the new one is signed
		for i := range tc.Keepers {
			Ω(helpers.PgPing(ctx, verified(ctx, i))).To(Succeed())
		}

		out, code = tc.SignCertificates(ctx)
		Ω(code).To(Equal(0), out)
		Ω(out).NotTo(ContainSubstring("Created the intermediate"))
		Eventually(func(g Gomega) {
			requests, _, err := tc.APIClient.GetCertificateRequests()
			g.Ω(err).NotTo(HaveOccurred())
			g.Ω(requests).To(HaveLen(2))
			g.Ω(requests).To(HaveEach(HaveField("Pending()", BeFalse())))
		}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(helpers.PollInterval).Should(Succeed())

		// the keepers installed it (the request key is gone) and reloaded: the same postmaster
		for i := range tc.Keepers {
			Eventually(func(g Gomega) {
				// the keeper keeps them in <data-dir>/tls, next to the data directory of PostgreSQL
				code, out := tc.KeeperExec(ctx, i, []string{"ls", path.Join(path.Dir(helpers.KeeperPGData), "tls")})
				g.Ω(code).To(Equal(0), out)
				g.Ω(out).NotTo(ContainSubstring("request.key"))
			}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(helpers.PollInterval).Should(Succeed())
			Ω(helpers.PgPing(ctx, verified(ctx, i))).To(Succeed())
			Ω(startTime(ctx, i)).To(Equal(started[i]), "keeper %d restarted", i)
		}
	})

	It("serves clients through the proxy, verified with the address of the proxy", func(ctx context.Context) {
		// from the network of the cluster, where the proxy has the address it advertises (its alias proxy)
		root := path.Join(path.Dir(helpers.KeeperPGData), "tls", "root.crt")
		code, out := tc.KeeperExec(ctx, 0, []string{"psql", "-XAtc", "show ssl",
			"host=proxy port=25432 user=postgres dbname=postgres sslmode=verify-full sslrootcert=" + root},
			tcexec.WithEnv([]string{"PGPASSWORD=test123"}))
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("on"))
	})
})
