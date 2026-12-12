// Package helpers runs orion clusters in containers for the end-to-end test suites (tests/system, tests/cli, ...):
// etcd, the api, sentinels, keepers, a proxy, and orion-cli commands, with Ginkgo and Gomega assertions.
package helpers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	mobyclient "github.com/moby/moby/client"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/pki"
	"github.com/pgvillage-tools/orion/internal/util"
	client "github.com/pgvillage-tools/orion/pkg/api_client"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/modules/etcd"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// LocalHost is the address of the mapped ports of the containers
	LocalHost  = "127.0.0.1"
	pgPassword = "test123"
	// DefaultKeepers is the number of keepers of a test cluster
	DefaultKeepers = 3
	// APITimeout is the timeout of the api client of the tests
	APITimeout = 5 * time.Second
	// APIUnavailableRetries is how often the api client of the tests retries a request the api answered with 503: its
	// store didn't answer in time, which happens when etcd stalls on a busy CI runner
	APIUnavailableRetries = 5
	// PrimaryTimeout is the time a cluster gets to elect a primary
	PrimaryTimeout = 3 * time.Minute
	// PollInterval is the interval for polling the cluster with Eventually
	PollInterval = 2 * time.Second
	// apiStopTimeout is how long RestartAPI gives the api to stop
	apiStopTimeout = 10 * time.Second
	// apiRestartTimeout is how long RestartAPI waits until the api is in its mode again
	apiRestartTimeout = time.Minute
)

// failed is set when a test fails, so the containers are kept (and their logs are shown)
var failed bool

// Cluster is an orion cluster in containers: etcd, the api, a sentinel, keepers and a proxy
type Cluster struct {
	Network *testcontainers.DockerNetwork
	Etcd    *etcd.EtcdContainer
	// StoreTLS makes etcd require TLS with client certificates; set it before the cluster starts
	// InitialClusterSpec starts the sentinel with --initial-cluster-spec: the sentinel, not the api, creates the
	// cluster; set it before StartMembers
	InitialClusterSpec *apiv1.Spec
	StoreTLS           bool
	// KeeperMounts are mounted in every keeper (e.g. a volume with a WAL archive); set them before StartMembers
	KeeperMounts testcontainers.ContainerMounts
	// KeeperNetworks are networks the keepers join next to the network of the cluster (e.g. the network of another
	// cluster that a standby cluster replicates from); set them before StartMembers
	KeeperNetworks []string
	// KeeperTLS makes the keepers wait for a signed certificate before they start PostgreSQL, like orion-keeper does
	// by default; StartMembers then returns once they requested one (sign them with `pki sign`), without the proxy
	// (StartProxy). Without it, the keepers start PostgreSQL without TLS until a certificate is signed
	// (--pg-start-without-tls), so the tests need no signer. Set it before StartMembers.
	KeeperTLS bool
	store     store
	API       testcontainers.Container
	Sentinel  testcontainers.Container
	Proxy     testcontainers.Container
	Keepers   []testcontainers.Container
	all       []testcontainers.Container
	// tmpDir holds the files of the cluster (e.g. the certificates); it is removed with the cluster, when the node
	// that started it (StartStore) ends
	tmpDir string

	// PKI holds the directories with the certificates of the api and of the client of the tests
	PKI pki.InitOptions
	// APIClient connects to the api over mTLS, with the certificate of the cli
	APIClient client.Connection
	// ProbeURL is the base url of the probe port of the api, e.g. http://127.0.0.1:32768
	ProbeURL string
	// ProbeClient connects to the probe port of the api (plain http)
	ProbeClient client.Connection
	// pgConn holds the connection parameters for postgres, without the port
	pgConn PgConnParams
}

// Start starts a cluster with numKeepers keepers and initializes it (new) through the api. It fills tc while it
// starts the containers, so terminate can clean up (and show the logs) after a failure halfway. Tests that change
// the cluster (e.g. fail or remove a keeper) should start their own cluster; tests that only read can use
// sharedCluster.
func (tc *Cluster) Start(ctx context.Context, numKeepers int) {
	tc.StartWithSpec(ctx, numKeepers, DefaultSpec())
}

// DefaultSpec returns the spec Start creates a test cluster with: a new cluster, with the defaults of orion apart from
// a shorter sleepInterval
func DefaultSpec() *apiv1.Spec {
	return &apiv1.Spec{
		DefaultSUReplAccessMode: util.ToPtr(apiv1.SUReplAccessAll),
		PGParameters:            apiv1.PGParameters{},
		PGHBA:                   []string{},
		InitMode:                util.ToPtr(apiv1.New),
		// the sentinel and the keepers check every 2 seconds instead of 5: starting a cluster and a failover take
		// many checks, so this saves about a third of the run time of the suite (#486)
		SleepInterval: &apiv1.Duration{Duration: 2 * time.Second},
	}
}

// StartWithSpec starts a cluster like Start, created with spec
func (tc *Cluster) StartWithSpec(ctx context.Context, numKeepers int, spec *apiv1.Spec) {
	tc.StartAPI(ctx)

	httpCode, err := tc.APIClient.PostCluster(spec)
	Ω(err).NotTo(HaveOccurred())
	Ω(httpCode).To(Equal(http.StatusCreated))

	tc.StartMembers(ctx, numKeepers)
}

// StartMembers starts the sentinel, numKeepers keepers and the proxy of a cluster whose api runs (startAPI). It is the
// last part of start; on its own, it is for tests that create the cluster themselves.
func (tc *Cluster) StartMembers(ctx context.Context, numKeepers int) {
	var err error
	var initialSpecFile string
	if tc.InitialClusterSpec != nil {
		initialSpecFile = filepath.Join(tc.tmpDir, "initial-cluster-spec.json")
		data, marshalErr := json.Marshal(tc.InitialClusterSpec)
		Ω(marshalErr).NotTo(HaveOccurred())
		Ω(os.WriteFile(initialSpecFile, data, apiPKIFileMode)).To(Succeed())
	}
	tc.Sentinel, err = runSentinel(ctx, tc.store, tc.Network, initialSpecFile)
	tc.add(tc.Sentinel)
	Ω(err).NotTo(HaveOccurred())

	for i := range numKeepers {
		alias := fmt.Sprintf("keeper_%d", i)
		settings := map[string]string{
			"pg-repl-password":  pgPassword,
			"pg-su-password":    pgPassword,
			"pg-listen-address": alias,
		}
		waitLog := "postgres hba entries not changed"
		if tc.KeeperTLS {
			waitLog = "requested a certificate for PostgreSQL"
		} else {
			settings["pg-start-without-tls"] = "true"
		}
		if len(tc.KeeperNetworks) > 0 {
			// on more networks, postgres listens on all of them (the published port may reach the keeper on another
			// network than the one of its alias), and the keeper advertises its alias
			settings["pg-listen-address"] = "*"
			settings["pg-advertise-address"] = alias
		}
		cnt, keeperErr := runKeeper(ctx, tc.store, tc.Network, map[string][]string{tc.Network.Name: {alias}},
			maps.Clone(settings), tc.KeeperMounts, tc.KeeperNetworks, waitLog)
		tc.add(cnt)
		Ω(keeperErr).NotTo(HaveOccurred())
		tc.Keepers = append(tc.Keepers, cnt)
	}

	if !tc.KeeperTLS {
		tc.StartProxy(ctx)
	}
}

// StartProxy starts the proxy, and waits until it proxies to the primary. StartMembers does that, unless KeeperTLS:
// then there is no primary until the certificates are signed, so start it after that.
func (tc *Cluster) StartProxy(ctx context.Context) {
	var err error
	tc.Proxy, err = runProxy(ctx, tc.store, tc.Network, map[string][]string{tc.Network.Name: {"proxy"}})
	tc.add(tc.Proxy)
	Ω(err).NotTo(HaveOccurred())
}

// StartAPI starts the network, etcd and the api (with new certificates), and connects the clients of the tests to the
// api. It is the first part of start; on its own, it is for tests of the api that need no keepers.
func (tc *Cluster) StartAPI(ctx context.Context) {
	tc.StartStore(ctx)

	// create the certificates for the api and the client of this test framework
	// the api certificate is also valid for apiAlias, so a client in another container (e.g. orion-cli) can connect
	tc.PKI = pki.InitOptions{CLIDir: filepath.Join(tc.tmpDir, "cli"), APIDir: filepath.Join(tc.tmpDir, "api"),
		APISANs: []string{apiAlias}}
	_, err := pki.Init(tc.PKI)
	Ω(err).NotTo(HaveOccurred())

	tc.RunAPI(ctx)
}

// StartStore starts the network and etcd: the first part of StartAPI. On its own, it is for tests that create the
// certificates of the api themselves (e.g. with PKIInit), and then start the api with RunAPI.
func (tc *Cluster) StartStore(ctx context.Context) {
	// RYUK requires permissions we don't need and don't want to implement
	Ω(os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")).To(Succeed())
	tc.tmpDir = GinkgoT().TempDir()

	tc.pgConn = PgConnParams{
		"host":     "localhost",
		"user":     pgUser,
		"password": pgPassword,
		"dbname":   pgDatabase,
	}
	var err error
	tc.Network, err = network.New(ctx)
	Ω(err).NotTo(HaveOccurred())

	var storeTLS *pki.InitOptions
	if tc.StoreTLS {
		// certificates for etcd and its clients, like the ones of the api: a server certificate for etcd, and a
		// client certificate for the orion containers
		storeTLS = &pki.InitOptions{CLIDir: filepath.Join(tc.tmpDir, "store-client"),
			APIDir: filepath.Join(tc.tmpDir, "store-server"), APISANs: []string{etcdHost(tc.Network)}}
		_, err = pki.Init(*storeTLS)
		Ω(err).NotTo(HaveOccurred())
	}
	tc.Etcd, tc.store, err = runEtcd(ctx, etcdImage, tc.Network, storeTLS)
	if tc.Etcd != nil {
		tc.all = []testcontainers.Container{tc.Etcd}
	}
	Ω(err).NotTo(HaveOccurred())
}

// RunAPI starts the api with the certificates in tc.PKI.APIDir, and connects the clients of the tests to it, the api
// client with the cli certificate in tc.PKI.CLIDir: the last part of StartAPI
func (tc *Cluster) RunAPI(ctx context.Context) {
	tc.runAPI(ctx, tc.PKI.APIDir, nil)
	tc.connectAPI(ctx)
}

// RunAPIInBootstrapMode starts the api without certificates, so it starts in bootstrap mode, with secret as its
// bootstrap secret. Only the probe client of the tests connects to it; Bootstrap connects the api client.
func (tc *Cluster) RunAPIInBootstrapMode(ctx context.Context, secret string) {
	tc.PKI = pki.InitOptions{CLIDir: filepath.Join(tc.tmpDir, "cli")}
	tc.runAPI(ctx, "", map[string]string{"ORIONAPI_BOOTSTRAP_SECRET": secret})
	tc.connectProbe(ctx)
}

// runAPI runs the api container with the api files in pkiDir (none when empty) and the extra environment in env
func (tc *Cluster) runAPI(ctx context.Context, pkiDir string, env map[string]string) {
	var err error
	tc.API, err = runAPI(ctx, tc.store, tc.Network, map[string][]string{tc.Network.Name: {apiAlias}}, pkiDir, env)
	tc.add(tc.API)
	Ω(err).NotTo(HaveOccurred())
}

// connectAPI connects the clients of the tests to the api: the api client with the cli certificate in tc.PKI.CLIDir,
// and the probe client
func (tc *Cluster) connectAPI(ctx context.Context) {
	clientTLS, err := pki.CLIFiles(tc.PKI.CLIDir).ClientConfig()
	Ω(err).NotTo(HaveOccurred())
	apiPort, err := tc.API.MappedPort(ctx, fmt.Sprintf(tcpPortFormat, APIInternalPort))
	Ω(err).NotTo(HaveOccurred())
	tc.APIClient = client.NewTLSConnection(LocalHost, apiPort.Num(), APITimeout, clientTLS).
		WithUnavailableRetries(APIUnavailableRetries)
	tc.connectProbe(ctx)
}

// connectProbe connects the probe client of the tests to the probe port of the api
func (tc *Cluster) connectProbe(ctx context.Context) {
	probePort, err := tc.API.MappedPort(ctx, fmt.Sprintf(tcpPortFormat, apiProbeInternalPort))
	Ω(err).NotTo(HaveOccurred())
	tc.ProbeURL = fmt.Sprintf("http://%s:%s", LocalHost, probePort.Port())
	tc.ProbeClient = client.NewConnection(endpoints.HTTP, LocalHost, probePort.Num(), APITimeout)
}

// APIServerCertificates connects to the api port with TLS and returns the certificates the api presents: its own
// certificate first, then its chain. With verify, it verifies them like the cli does, against the CA in tc.PKI.CLIDir
// and for the name apiAlias (with the client certificate of the cli, which normal mode requires); without, it accepts
// any certificate (e.g. the temporary one of bootstrap mode).
func (tc *Cluster) APIServerCertificates(ctx context.Context, verify bool) []*x509.Certificate {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true} //nolint:gosec // only to read it
	if verify {
		var err error
		cfg, err = pki.CLIFiles(tc.PKI.CLIDir).ClientConfig()
		Ω(err).NotTo(HaveOccurred())
		cfg.ServerName = apiAlias
	}
	apiPort, err := tc.API.MappedPort(ctx, fmt.Sprintf(tcpPortFormat, APIInternalPort))
	Ω(err).NotTo(HaveOccurred())
	dialer := tls.Dialer{Config: cfg}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(LocalHost, apiPort.Port()))
	Ω(err).NotTo(HaveOccurred())
	defer func() { _ = conn.Close() }()
	tlsConn, ok := conn.(*tls.Conn)
	Ω(ok).To(BeTrue())
	return tlsConn.ConnectionState().PeerCertificates
}

// RestartAPI stops the api container and starts it again, with the files it has, and waits until it is in mode (on
// its probe port). In normal mode, it connects the api client of the tests again (the mapped ports can change).
func (tc *Cluster) RestartAPI(ctx context.Context, mode string) {
	stopTimeout := apiStopTimeout
	Ω(tc.API.Stop(ctx, &stopTimeout)).To(Succeed())
	Ω(tc.API.Start(ctx)).To(Succeed())
	if mode == endpoints.ModeNormal {
		tc.connectAPI(ctx)
	} else {
		tc.connectProbe(ctx)
	}
	Eventually(func(g Gomega) string {
		m, _, err := tc.ProbeClient.Mode()
		g.Ω(err).NotTo(HaveOccurred())
		return m.Mode
	}).WithContext(ctx).WithTimeout(apiRestartTimeout).WithPolling(PollInterval).Should(Equal(mode))
}

// SharedCluster registers the BeforeSuite that starts a cluster with numKeepers keepers once, for all specs that only
// read from it, and the AfterSuite that removes it (and shows the logs of its containers when a spec failed). Call it
// once, at the top level of a suite.
func SharedCluster(numKeepers int) *Cluster {
	tc := &Cluster{}
	BeforeSuite(func(ctx context.Context) {
		// until the cluster runs: when it fails to start, show the logs of the containers
		failed = true
		tc.Start(ctx, numKeepers)
		failed = false
	}, NodeTimeout(ClusterTimeout))
	AfterEach(func() {
		if CurrentSpecReport().Failed() {
			failed = true
		}
	})
	AfterSuite(func(ctx context.Context) {
		tc.Terminate(ctx, failed)
	})
	return tc
}

// WithOwnCluster starts a cluster for the specs of the (Ordered) container it is called in, and removes it after them.
// Use it for tests that change the cluster, e.g. fail or remove a keeper.
func WithOwnCluster(numKeepers int) *Cluster {
	return withOwn(func(tc *Cluster, ctx context.Context) { tc.Start(ctx, numKeepers) })
}

// WithOwnClusterSpec is WithOwnCluster for a cluster created with spec (e.g. DefaultSpec with sync replication)
func WithOwnClusterSpec(numKeepers int, spec *apiv1.Spec) *Cluster {
	return withOwn(func(tc *Cluster, ctx context.Context) { tc.StartWithSpec(ctx, numKeepers, spec) })
}

// WithOwnClusterSetup is WithOwnClusterSpec for a cluster that setup prepares when it starts (in the BeforeAll, so
// after the specs before it in an Ordered container): setup sets the options of the cluster (e.g. KeeperMounts) and
// returns its spec
func WithOwnClusterSetup(numKeepers int, setup func(ctx context.Context, tc *Cluster) *apiv1.Spec) *Cluster {
	return withOwn(func(tc *Cluster, ctx context.Context) {
		tc.StartWithSpec(ctx, numKeepers, setup(ctx, tc))
	})
}

// KeeperPGData is the postgres data directory in the keeper image (ORIONKEEPER_DATA_DIR=/pgdata)
const KeeperPGData = "/pgdata/postgres"

// KeeperExec runs the command args (an argv, without a shell) in keeper i, as the user of the image (postgres) unless
// opts set another one (tcexec.WithUser) or env vars (tcexec.WithEnv), and returns the exit code and the output
func (tc *Cluster) KeeperExec(ctx context.Context, i int, args []string, opts ...tcexec.ProcessOption) (int, string) {
	code, out, err := tc.Keepers[i].Exec(ctx, args, append([]tcexec.ProcessOption{tcexec.Multiplexed()}, opts...)...)
	Ω(err).NotTo(HaveOccurred(), "exec %q in keeper %d", args, i)
	output, err := io.ReadAll(out)
	Ω(err).NotTo(HaveOccurred(), "output of %q in keeper %d", args, i)
	return code, string(output)
}

// KillPostgres stops postgres in keeper i hard (kill -9 of the postmaster), while the keeper keeps running
func (tc *Cluster) KillPostgres(ctx context.Context, i int) {
	rc, err := tc.Keepers[i].CopyFileFromContainer(ctx, path.Join(KeeperPGData, "postmaster.pid"))
	Ω(err).NotTo(HaveOccurred(), "postmaster.pid of keeper %d", i)
	defer func() { _ = rc.Close() }()
	content, err := io.ReadAll(rc)
	Ω(err).NotTo(HaveOccurred(), "postmaster.pid of keeper %d", i)
	// the first line is the pid of the postmaster
	first, _, _ := strings.Cut(string(content), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	Ω(err).NotTo(HaveOccurred(), "postmaster.pid of keeper %d: %q", i, content)
	Ω(pid).To(BeNumerically(">", 1), "postmaster.pid of keeper %d", i)
	cmd := []string{"kill", "-9", strconv.Itoa(pid)}
	code, out := tc.KeeperExec(ctx, i, cmd)
	Ω(code).To(Equal(0), "%q in keeper %d: %s", cmd, i, out)
}

const (
	// removeDataDirTimeout is how long RemoveDataDir retries rm until the backends of a killed postmaster are gone
	removeDataDirTimeout = 10 * time.Second
	// removeDataDirInterval is the time between those retries
	removeDataDirInterval = 100 * time.Millisecond
)

// RemoveDataDir removes the postgres data directory of keeper i. After KillPostgres, the backends of the killed
// postmaster can still write a file (e.g. in pg_stat) for a moment, which makes rm fail with "Directory not empty":
// it retries until they are gone.
func (tc *Cluster) RemoveDataDir(ctx context.Context, i int) {
	cmd := []string{"rm", "-rf", KeeperPGData}
	Eventually(func(g Gomega) {
		code, out := tc.KeeperExec(ctx, i, cmd)
		g.Ω(code).To(Equal(0), "%q in keeper %d: %s", cmd, i, out)
	}).WithContext(ctx).WithTimeout(removeDataDirTimeout).WithPolling(removeDataDirInterval).Should(Succeed())
}

// KeeperIP returns the address of keeper i on the network of the cluster, for a client on that network that can't use
// its alias (e.g. a keeper of another cluster, with the same alias on its own network)
func (tc *Cluster) KeeperIP(ctx context.Context, i int) string {
	inspect, err := tc.Keepers[i].Inspect(ctx)
	Ω(err).NotTo(HaveOccurred())
	settings, ok := inspect.NetworkSettings.Networks[tc.Network.Name]
	Ω(ok).To(BeTrue(), "keeper %d is not on network %s", i, tc.Network.Name)
	return settings.IPAddress.String()
}

// RemoveVolume removes a volume (e.g. of KeeperMounts) once the containers that use it are gone: testcontainers
// doesn't remove volumes. It only reports a failure, e.g. when ORION_TEST_KEEP kept the containers that use it.
func RemoveVolume(ctx context.Context, name string) {
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err == nil {
		defer func() { _ = cli.Close() }()
		_, err = cli.VolumeRemove(ctx, name, mobyclient.VolumeRemoveOptions{Force: true})
	}
	if err != nil {
		GinkgoWriter.Printf("cannot remove volume %s: %v\n", name, err)
	}
}

// WithOwnClusterInitialSpec starts etcd, the api, a sentinel with --initial-cluster-spec (spec), numKeepers keepers
// and a proxy, without creating the cluster through the api: the sentinel creates it
func WithOwnClusterInitialSpec(numKeepers int, spec *apiv1.Spec) *Cluster {
	return withOwn(func(tc *Cluster, ctx context.Context) {
		tc.InitialClusterSpec = spec
		tc.StartAPI(ctx)
		tc.StartMembers(ctx, numKeepers)
	})
}

// WithOwnClusterStoreTLS is WithOwnCluster with an etcd that requires TLS with client certificates
func WithOwnClusterStoreTLS(numKeepers int) *Cluster {
	return withOwn(func(tc *Cluster, ctx context.Context) {
		tc.StoreTLS = true
		tc.Start(ctx, numKeepers)
	})
}

// Etcdctl runs etcdctl in the etcd container of a cluster with StoreTLS, against https://localhost:2379 with the root
// CA of the store, and with the client certificate when withClientCert is set. It returns the exit code and the
// output.
func (tc *Cluster) Etcdctl(ctx context.Context, withClientCert bool, args ...string) (int, string) {
	cmd := []string{"etcdctl", "--endpoints=https://localhost:2379",
		"--cacert=" + path.Join(storeClientPKIDir, pki.CLICAFile)}
	if withClientCert {
		cmd = append(cmd, "--cert="+path.Join(storeClientPKIDir, pki.CLICertFile),
			"--key="+path.Join(storeClientPKIDir, pki.CLIKeyFile))
	}
	code, out, err := tc.Etcd.Exec(ctx, append(cmd, args...), tcexec.Multiplexed())
	Ω(err).NotTo(HaveOccurred())
	output, err := io.ReadAll(out)
	Ω(err).NotTo(HaveOccurred())
	return code, string(output)
}

// WithOwnAPI starts etcd and the api (no sentinel, keepers or proxy) for the specs of the (Ordered) container it is
// called in, and removes them after them. Use it for tests that break the api or its store, e.g. pause etcd.
func WithOwnAPI() *Cluster {
	return withOwn((*Cluster).StartAPI)
}

// WithOwnStore starts the network and etcd (no api) for the specs of the (Ordered) container it is called in, and
// removes them after them. Use it for tests that start the api themselves, e.g. with certificates from PKIInit.
func WithOwnStore() *Cluster {
	return withOwn((*Cluster).StartStore)
}

// withOwn registers the BeforeAll that starts a test cluster with start, and the AfterAll that removes it (and shows
// the logs of its containers when one of the specs failed)
func withOwn(start func(tc *Cluster, ctx context.Context)) *Cluster {
	tc := &Cluster{}
	// whether starting the cluster or one of the specs of this container failed
	ownFailed := false
	BeforeAll(func(ctx context.Context) {
		ownFailed = true
		start(tc, ctx)
		ownFailed = false
	}, NodeTimeout(ClusterTimeout))
	// For the last spec of an Ordered container, Ginkgo runs AfterAll before the AfterEach of the suite (which sets
	// failed), but after the AfterEach of the container itself: this one.
	AfterEach(func() {
		if CurrentSpecReport().Failed() {
			ownFailed = true
		}
	})
	AfterAll(func(ctx context.Context) {
		if ownFailed {
			failed = true
		}
		tc.Terminate(ctx, ownFailed)
	})
	return tc
}

// WaitForPrimary waits until the status of the cluster (from the api) has a primary keeper, and returns its uid
func (tc *Cluster) WaitForPrimary() string {
	var primary string
	Eventually(func(g Gomega) {
		status, httpCode, err := tc.APIClient.GetStatus()
		g.Ω(err).NotTo(HaveOccurred())
		g.Ω(httpCode).To(Equal(http.StatusOK))
		var ok bool
		primary, ok = status.Status["primaryKeeper"].(string)
		g.Ω(ok).To(BeTrue(), "no primary keeper in %v", status.Status)
		g.Ω(primary).NotTo(BeEmpty())
	}).WithTimeout(PrimaryTimeout).WithPolling(PollInterval).Should(Succeed())
	return primary
}

// ConvergedFor is how long WaitForConverged wants the keepers to stay converged (two sentinel checks)
const ConvergedFor = 10 * time.Second

// WaitForConverged waits until all numKeepers keepers are healthy with their db at its wanted generation, and stay
// so for ConvergedFor (so they aren't between two generations). It returns the primary.
func (tc *Cluster) WaitForConverged(numKeepers int) string {
	var primary string
	converged := func(g Gomega) {
		status, _, err := tc.APIClient.GetStatus()
		g.Ω(err).NotTo(HaveOccurred())
		g.Ω(status.Keepers).To(HaveLen(numKeepers))
		for _, k := range status.Keepers {
			g.Ω(k.Healthy && k.PgHealthy).To(BeTrue(), "keeper %s", k.UID)
			g.Ω(k.PgCurrentGeneration).To(Equal(k.PgWantedGeneration), "keeper %s converged", k.UID)
		}
		var ok bool
		primary, ok = status.Status["primaryKeeper"].(string)
		g.Ω(ok && primary != "").To(BeTrue(), "no primary keeper in %v", status.Status)
	}
	Eventually(converged).WithTimeout(PrimaryTimeout).WithPolling(PollInterval).Should(Succeed())
	Consistently(converged).WithTimeout(ConvergedFor).WithPolling(PollInterval).Should(Succeed())
	return primary
}

// keeperAddressRe matches the listen address of a keeper of a test cluster: its network alias keeper_<index>
var keeperAddressRe = regexp.MustCompile(`^keeper_(\d+):\d+$`)

// KeeperIndex returns the index in tc.Keepers of the keeper with uid, from its listen address (keeper_<index>:port).
// Call it while the keeper is healthy: once the sentinel fails a keeper over, its listen address is gone.
func (tc *Cluster) KeeperIndex(uid string) int {
	keeper, httpCode, err := tc.APIClient.GetKeeper(uid)
	Ω(err).NotTo(HaveOccurred())
	Ω(httpCode).To(Equal(http.StatusOK))
	m := keeperAddressRe.FindStringSubmatch(keeper.ListenAddress)
	Ω(m).NotTo(BeNil(), "keeper %s listens on %q", uid, keeper.ListenAddress)
	i, err := strconv.Atoi(m[1])
	Ω(err).NotTo(HaveOccurred())
	Ω(i).To(BeNumerically("<", len(tc.Keepers)))
	return i
}

// ProbeGet gets ep from the probe port and returns the status code and the body
func (tc *Cluster) ProbeGet(ctx context.Context, ep endpoints.ProbeEndPoint) (int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tc.ProbeURL+"/"+string(ep), nil)
	Ω(err).NotTo(HaveOccurred())
	resp, err := http.DefaultClient.Do(req)
	Ω(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	Ω(err).NotTo(HaveOccurred())
	return resp.StatusCode, string(body)
}

// AddSentinel starts another sentinel in the cluster, and returns its container
func (tc *Cluster) AddSentinel(ctx context.Context) testcontainers.Container {
	cnt, err := runSentinel(ctx, tc.store, tc.Network, "")
	tc.add(cnt)
	Ω(err).NotTo(HaveOccurred())
	return cnt
}

// add adds a container to the containers of the cluster (also when it failed to start, so it gets cleaned up)
func (tc *Cluster) add(cnt testcontainers.Container) {
	if cnt != nil {
		tc.all = append(tc.all, cnt)
	}
}

// KeeperConn returns the connection parameters for the postgres of keeper i
func (tc *Cluster) KeeperConn(ctx context.Context, i int) PgConnParams {
	port, err := tc.Keepers[i].MappedPort(ctx, fmt.Sprintf(tcpPortFormat, keeperInternalPort))
	Ω(err).NotTo(HaveOccurred())
	return tc.pgConn.SetParam("port", port.Port())
}

// ProxyConn returns the connection parameters for postgres through the proxy
func (tc *Cluster) ProxyConn(ctx context.Context) PgConnParams {
	port, err := tc.Proxy.MappedPort(ctx, fmt.Sprintf(tcpPortFormat, proxyInternalPort))
	Ω(err).NotTo(HaveOccurred())
	return tc.pgConn.SetParam("port", port.Port())
}

// keepEnv is the environment variable that keeps the containers of a cluster after its specs: "true" keeps them
// always, "failed" only when a spec failed. By default they are removed, also after a failure (the logs are dumped
// first): the clusters of failed specs that keep running starve the next clusters on a local machine.
const keepEnv = "ORION_TEST_KEEP"

// keepContainers returns whether Terminate keeps the containers, from keepEnv and whether a spec failed
func keepContainers(failed bool) bool {
	switch os.Getenv(keepEnv) {
	case "true":
		return true
	case "failed":
		return failed
	default:
		return false
	}
}

// Terminate removes the containers and the network of the cluster. When a test failed, it first writes the logs of
// all containers to stdout. keepEnv keeps them.
func (tc *Cluster) Terminate(ctx context.Context, failed bool) {
	if tc == nil {
		return
	}
	if failed {
		tc.dumpLogs(ctx)
	}
	if keepContainers(failed) {
		GinkgoWriter.Printf("keeping the containers of the cluster\n")
		return
	}
	for _, cnt := range tc.all {
		// A spec may leave a container paused: its DeferCleanup that unpauses it runs after the AfterAll that calls
		// terminate. Docker stops a paused container, podman refuses to ("container state improper").
		_ = unpause(ctx, cnt) // fails for a container that isn't paused
		Ω(cnt.Terminate(ctx)).To(Succeed())
	}
	if tc.Network != nil {
		Ω(tc.Network.Remove(ctx)).To(Succeed())
	}
}

// logTailLines is the number of lines of every container's log that dumpLogs shows
const logTailLines = 300

// logDirEnv is the environment variable with a directory where dumpLogs also writes the full logs of the containers
// of a failed cluster, one file per container (CI uploads it as an artifact): the tail in the output may start too
// late to show what went wrong.
const logDirEnv = "ORION_TEST_LOG_DIR"

const (
	logDirMode  = 0o755
	logFileMode = 0o644
)

// role returns what cnt is in the cluster (etcd, api, sentinel, proxy or keeper-i), or "container" when it isn't one
// of those (e.g. a sentinel added by AddSentinel)
func (tc *Cluster) role(cnt testcontainers.Container) string {
	id := cnt.GetContainerID()
	is := func(c testcontainers.Container) bool { return c != nil && c.GetContainerID() == id }
	switch {
	case tc.Etcd != nil && tc.Etcd.GetContainerID() == id:
		return "etcd"
	case is(tc.API):
		return "api"
	case is(tc.Sentinel):
		return "sentinel"
	case is(tc.Proxy):
		return "proxy"
	}
	for i, k := range tc.Keepers {
		if is(k) {
			return fmt.Sprintf("keeper-%d", i)
		}
	}
	return "container"
}

// logDir returns the directory for the full logs of the cluster in the directory of logDirEnv (created), named after
// the test file of the specs (or "shared" for the cluster of the suite) and the network of the cluster, or "" when
// logDirEnv isn't set or the directory can't be created
func (tc *Cluster) logDir() string {
	base := os.Getenv(logDirEnv)
	if base == "" {
		return ""
	}
	// the node that terminates a cluster is in this file: the test file is where its top container is
	name := "shared"
	if locations := CurrentSpecReport().ContainerHierarchyLocations; len(locations) > 0 {
		name = strings.TrimSuffix(filepath.Base(locations[0].FileName), "_test.go")
	}
	if tc.Network != nil {
		name += "-" + tc.Network.Name
	}
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, logDirMode); err != nil {
		fmt.Printf("cannot create the log directory %s: %v\n", dir, err)
		return ""
	}
	return dir
}

// dumpLogs writes the last logTailLines lines of the logs of all containers of the cluster to stdout, in a collapsible
// group in GitHub Actions, and with logDirEnv set, the full logs to files. It writes to stdout and not to the
// GinkgoWriter: it runs in AfterAll, which succeeds, and Ginkgo only shows the GinkgoWriter output of nodes that fail
// (unless it runs verbose).
func (tc *Cluster) dumpLogs(ctx context.Context) {
	group, endGroup := "===== logs of %s (last %d lines) =====\n", ""
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		group, endGroup = "::group::logs of %s (last %d lines)\n", "::endgroup::\n"
	}
	dir := tc.logDir()
	for i, cnt := range tc.all {
		name, _ := cnt.Name(ctx)
		label := tc.role(cnt) + " " + name
		logs, err := cnt.Logs(ctx)
		if err != nil {
			fmt.Printf("no logs for %s: %v\n", label, err)
			continue
		}
		data, _ := io.ReadAll(logs)
		_ = logs.Close()
		if dir != "" {
			file := filepath.Join(dir, fmt.Sprintf("%02d-%s-%s.log", i, tc.role(cnt), strings.TrimPrefix(name, "/")))
			if err := os.WriteFile(file, data, logFileMode); err != nil {
				fmt.Printf("cannot write the logs of %s: %v\n", label, err)
			}
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		if len(lines) > logTailLines {
			lines = lines[len(lines)-logTailLines:]
		}
		fmt.Printf(group, label, logTailLines)
		fmt.Println(strings.Join(lines, "\n"))
		fmt.Print(endGroup)
	}
	if dir != "" {
		fmt.Printf("the full logs of the containers are in %s\n", dir)
	}
}

// cliTimeout is how long a cli command in a container may run (failkeeper --wait waits for a failover)
const cliTimeout = 5 * time.Minute

// CLI runs orion-cli with args in a container on the network of the cluster, connected to the api and logged in with
// the client certificate of the cluster, like a user would. It returns the output (stdout and stderr) and the exit
// code.
func (tc *Cluster) CLI(ctx context.Context, args ...string) (string, int) {
	var files []testcontainers.ContainerFile
	for _, f := range []string{pki.CLICertFile, pki.CLIKeyFile, pki.CLICAFile} {
		files = append(files, testcontainers.ContainerFile{
			HostFilePath:      filepath.Join(tc.PKI.CLIDir, f),
			ContainerFilePath: path.Join(cliPKIDir, f),
			FileMode:          cliPKIFileMode,
		})
	}
	return tc.runCLI(ctx, nil, files, nil, args...)
}

// cliAPIDir is where PKIInit lets orion-cli pki init write the api certificates, in the cli container
const cliAPIDir = "/tmp/orion-api"

// copyFromCLI copies files from dir in the cli container cnt to hostDir
func copyFromCLI(ctx context.Context, cnt testcontainers.Container, dir, hostDir string, files ...string) {
	Ω(os.MkdirAll(hostDir, cliPKIDirMode)).To(Succeed())
	for _, f := range files {
		rc, err := cnt.CopyFileFromContainer(ctx, path.Join(dir, f))
		Ω(err).NotTo(HaveOccurred(), "copying %s from the cli container", path.Join(dir, f))
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		Ω(err).NotTo(HaveOccurred())
		Ω(os.WriteFile(filepath.Join(hostDir, f), data, cliPKIFileMode)).To(Succeed())
	}
}

// PKIInit creates the certificates like a user does, with `orion-cli pki init` in a cli container, and copies them
// out of it: the cli files to tc.PKI.CLIDir (for CLI and the api client of the tests), the api files to
// tc.PKI.APIDir (for RunAPI). The api certificate is also valid for apiAlias. It returns the output of the command.
func (tc *Cluster) PKIInit(ctx context.Context) string {
	tc.PKI = pki.InitOptions{CLIDir: filepath.Join(tc.tmpDir, "cli"), APIDir: filepath.Join(tc.tmpDir, "api")}
	copyOut := func(cnt testcontainers.Container) {
		copyFromCLI(ctx, cnt, cliPKIDir, tc.PKI.CLIDir, pki.CLICertFile, pki.CLIKeyFile, pki.CLICAFile)
		copyFromCLI(ctx, cnt, cliAPIDir, tc.PKI.APIDir, pki.APIServerCertFile, pki.APIServerKeyFile,
			pki.APIClientCAFile)
		// the CA (keys encrypted with the passphrase), for SignCertificates
		for dir, names := range cliCAFiles() {
			copyFromCLI(ctx, cnt, path.Join(cliPKIDir, dir), filepath.Join(tc.PKI.CLIDir, dir), names...)
		}
	}
	out, code := tc.runCLI(ctx, nil, nil, copyOut, "pki", "init", "--api-dir", cliAPIDir, "--api-san", apiAlias)
	Ω(code).To(Equal(0), out)
	return out
}

// Bootstrap bootstraps the api (started with RunAPIInBootstrapMode) like a user does, with `orion-cli bootstrap` and
// secret in a cli container; the api certificate is also valid for apiAlias. When it succeeds, it copies the cli files
// out of the container to tc.PKI.CLIDir, and connects the clients of the tests to the api with them. args are extra
// arguments for the command, e.g. the subject options. It returns the output and the exit code of the command.
func (tc *Cluster) Bootstrap(ctx context.Context, secret string, args ...string) (string, int) {
	copyOut := func(cnt testcontainers.Container) {
		if state, err := cnt.State(ctx); err == nil && state.ExitCode == 0 {
			copyFromCLI(ctx, cnt, cliPKIDir, tc.PKI.CLIDir, pki.CLICertFile, pki.CLIKeyFile, pki.CLICAFile)
			// the CA (keys encrypted with the passphrase), for JoinAPI
			for dir, names := range cliCAFiles() {
				copyFromCLI(ctx, cnt, path.Join(cliPKIDir, dir), filepath.Join(tc.PKI.CLIDir, dir), names...)
			}
		}
	}
	out, code := tc.runCLI(ctx, map[string]string{"ORIONCLI_BOOTSTRAP_SECRET": secret}, nil, copyOut,
		append([]string{"bootstrap", "--api-san", apiAlias}, args...)...)
	if code == 0 {
		tc.connectAPI(ctx)
	}
	return out, code
}

// runCLI runs orion-cli with args in a container on the network of the cluster, with the extra environment in env and
// files copied into it. after (when set) gets the container once the command exited, before it is removed. It returns
// the output and the exit code.
func (tc *Cluster) runCLI(ctx context.Context, env map[string]string, files []testcontainers.ContainerFile,
	after func(testcontainers.Container), args ...string) (string, int) {
	cmd := append([]string{"--host", apiAlias, "--port", strconv.Itoa(APIInternalPort)}, args...)
	// pki init and bootstrap encrypt the CA keys with a passphrase; the container has no terminal to prompt on
	cliEnv := map[string]string{"ORIONCLI_CA_PASSPHRASE": cliCAPassphrase}
	maps.Copy(cliEnv, env)
	cnt, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:      "cli",
			Cmd:        cmd,
			Env:        cliEnv,
			Files:      files,
			Networks:   []string{tc.Network.Name},
			WaitingFor: wait.ForExit().WithExitTimeout(cliTimeout),
		},
		Started: true,
	})
	if cnt != nil {
		defer func() { _ = cnt.Terminate(ctx) }()
	}
	Ω(err).NotTo(HaveOccurred(), "orion-cli %v", args)
	state, err := cnt.State(ctx)
	Ω(err).NotTo(HaveOccurred())
	logs, err := cnt.Logs(ctx)
	Ω(err).NotTo(HaveOccurred())
	defer func() { _ = logs.Close() }()
	out, err := io.ReadAll(logs)
	Ω(err).NotTo(HaveOccurred())
	fmt.Fprintf(GinkgoWriter, "$ orion-cli %s\n%s(exit %d)\n", strings.Join(args, " "), out, state.ExitCode)
	if after != nil {
		after(cnt)
	}
	return string(out), state.ExitCode
}

// tcpPortFormat formats a container port for MappedPort
const tcpPortFormat = "%d/tcp"

// cliCAFiles returns the files of the CA in the cli directory, by their directory below it
func cliCAFiles() map[string][]string {
	return map[string][]string{
		pki.CLICADir: {"root.crt", "root.key"},
		path.Join(pki.CLICADir, pki.ServerIntermediate):    {"ca.crt", "ca.key"},
		path.Join(pki.CLICADir, pki.APIClientIntermediate): {"ca.crt", "ca.key"},
	}
}

// RunExtraAPIInBootstrapMode starts another api of the cluster (the same store and cluster name) without
// certificates, with the network alias alias and secret as its bootstrap secret, and returns it with a client of its
// probe port. The cluster removes it at the end.
func (tc *Cluster) RunExtraAPIInBootstrapMode(ctx context.Context, alias, secret string) (testcontainers.Container,
	client.Connection) {
	cnt, err := runAPI(ctx, tc.store, tc.Network, map[string][]string{tc.Network.Name: {alias}}, "",
		map[string]string{"ORIONAPI_BOOTSTRAP_SECRET": secret})
	tc.add(cnt)
	Ω(err).NotTo(HaveOccurred())
	probePort, err := cnt.MappedPort(ctx, fmt.Sprintf(tcpPortFormat, apiProbeInternalPort))
	Ω(err).NotTo(HaveOccurred())
	return cnt, client.NewConnection(endpoints.HTTP, LocalHost, probePort.Num(), APITimeout)
}

// JoinAPI bootstraps the api with the network alias alias (started with RunExtraAPIInBootstrapMode) like a user does,
// with `orion-cli bootstrap --join` and secret in a cli container that has the certificates and the CA of the first
// bootstrap (Bootstrap); the api certificate is also valid for alias. It returns the output and the exit code.
func (tc *Cluster) JoinAPI(ctx context.Context, alias, secret string) (string, int) {
	return tc.runCLI(ctx, map[string]string{"ORIONCLI_BOOTSTRAP_SECRET": secret}, tc.cliFilesWithCA(), nil,
		"bootstrap", "--join", "--host", alias, "--api-san", alias)
}

// CLIOn runs orion-cli with args like CLI, against the api with the network alias alias
func (tc *Cluster) CLIOn(ctx context.Context, alias string, args ...string) (string, int) {
	return tc.CLI(ctx, append(args, "--host", alias)...)
}

// cliFilesWithCA returns the files of the cli in tc.PKI.CLIDir with its CA, to copy into a cli container
func (tc *Cluster) cliFilesWithCA() []testcontainers.ContainerFile {
	var files []testcontainers.ContainerFile
	add := func(dir, name string) {
		files = append(files, testcontainers.ContainerFile{
			HostFilePath:      filepath.Join(tc.PKI.CLIDir, dir, name),
			ContainerFilePath: path.Join(cliPKIDir, dir, name),
			FileMode:          cliPKIFileMode,
		})
	}
	for _, f := range []string{pki.CLICertFile, pki.CLIKeyFile, pki.CLICAFile} {
		add("", f)
	}
	for dir, names := range cliCAFiles() {
		for _, name := range names {
			add(dir, name)
		}
	}
	return files
}

// BootstrapOn runs a plain `orion-cli bootstrap` (a new PKI) with secret against the api with the network alias
// alias, from a cli container without any files, and returns the output and the exit code
func (tc *Cluster) BootstrapOn(ctx context.Context, alias, secret string) (string, int) {
	return tc.runCLI(ctx, map[string]string{"ORIONCLI_BOOTSTRAP_SECRET": secret}, nil, nil,
		"bootstrap", "--host", alias, "--api-san", alias)
}

// Probe runs `orion-cli probe` against the api from a cli container without any files (it needs no certificates),
// and returns the output and the exit code
func (tc *Cluster) Probe(ctx context.Context, args ...string) (string, int) {
	return tc.runCLI(ctx, nil, nil, nil,
		append([]string{"probe", "--probe-port", strconv.Itoa(apiProbeInternalPort)}, args...)...)
}

// CLIWithCA runs orion-cli with args like CLI, in a container that also has the CA of the cli (with its keys,
// encrypted with the passphrase), e.g. for the pki renew commands
func (tc *Cluster) CLIWithCA(ctx context.Context, args ...string) (string, int) {
	return tc.runCLI(ctx, nil, tc.cliFilesWithCA(), nil, args...)
}

// SignCertificates runs `orion-cli pki sign` with args in a container with the CA of the cli, and returns the output
// and the exit code. It copies the postgres intermediate out again, so every run signs with the same one.
func (tc *Cluster) SignCertificates(ctx context.Context, args ...string) (string, int) {
	files := tc.cliFilesWithCA()
	dir := path.Join(pki.CLICADir, pki.PostgresIntermediate)
	for _, name := range []string{"ca.crt", "ca.key"} {
		if _, err := os.Stat(filepath.Join(tc.PKI.CLIDir, dir, name)); err == nil {
			files = append(files, testcontainers.ContainerFile{
				HostFilePath:      filepath.Join(tc.PKI.CLIDir, dir, name),
				ContainerFilePath: path.Join(cliPKIDir, dir, name),
				FileMode:          cliPKIFileMode,
			})
		}
	}
	copyOut := func(cnt testcontainers.Container) {
		if state, err := cnt.State(ctx); err == nil && state.ExitCode == 0 {
			if _, err = cnt.CopyFileFromContainer(ctx, path.Join(cliPKIDir, dir, "ca.crt")); err == nil {
				copyFromCLI(ctx, cnt, path.Join(cliPKIDir, dir), filepath.Join(tc.PKI.CLIDir, dir), "ca.crt", "ca.key")
			}
		}
	}
	return tc.runCLI(ctx, nil, files, copyOut, append([]string{"pki", "sign"}, args...)...)
}

// PKIRootFile returns the file with the root of the PKI of the cluster, e.g. for sslrootcert
func (tc *Cluster) PKIRootFile() string {
	return filepath.Join(tc.PKI.CLIDir, pki.CLICAFile)
}
