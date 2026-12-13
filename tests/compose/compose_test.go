package compose_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
)

const (
	// project is the compose project of the test, so it doesn't touch a compose cluster of the user
	project = "orion-e2e-compose"
	// tag is the tag the test gives the images of this build, as ORION_TAG and ORION_KEEPER_TAG
	tag      = "e2e"
	registry = "ghcr.io/pgvillage-tools/orion/"

	suPassword = "e2e-su-password"
)

// containerTool is docker, or podman with CONTAINER_TOOL=podman (like the Makefile)
func containerTool() string {
	if tool := os.Getenv("CONTAINER_TOOL"); tool != "" {
		return tool
	}
	return "docker"
}

// run runs a command, and returns its output (stdout and stderr) and its exit code
func run(ctx context.Context, name string, args ...string) (string, int) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	GinkgoWriter.Printf("$ %s %s\n%s\n", name, strings.Join(args, " "), out.String())
	if exitErr, ok := err.(*exec.ExitError); ok {
		return out.String(), exitErr.ExitCode()
	}
	Ω(err).NotTo(HaveOccurred(), "running %s", name)
	return out.String(), 0
}

var _ = Describe("the compose example", Ordered, func() {
	var (
		composeFile string
		envFile     string
	)
	// compose runs docker compose (or podman compose) on the compose file of the example, in the project of the test
	compose := func(ctx context.Context, args ...string) (string, int) {
		return run(ctx, containerTool(),
			append([]string{"compose", "--project-name", project, "--file", composeFile, "--env-file", envFile}, args...)...)
	}
	// cli runs orion-cli as the cli service, like the docs: docker compose run --rm cli <args>
	cli := func(ctx context.Context, args ...string) (string, int) {
		return compose(ctx, append([]string{"run", "--rm", "cli"}, args...)...)
	}
	primary := func(ctx context.Context, g Gomega) string {
		out, code := cli(ctx, "status")
		g.Ω(code).To(Equal(0), out)
		m := regexp.MustCompile(`Master Keeper: (\S+)`).FindStringSubmatch(out)
		g.Ω(m).To(HaveLen(2), out)
		return m[1]
	}
	// rootFile returns a file with the root of the PKI of the cluster, from the home directory of the cli
	// (~/.orion/cli/ca.crt, like the docs), to verify PostgreSQL with
	var rootFile string
	root := func(ctx context.Context, g Gomega) string {
		if rootFile == "" {
			out, code := compose(ctx, "run", "--rm", "--entrypoint", "cat", "cli", "/root/.orion/cli/ca.crt")
			g.Ω(code).To(Equal(0), out)
			pemRoot := regexp.MustCompile(`(?s)-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----`).FindString(out)
			g.Ω(pemRoot).NotTo(BeEmpty(), out)
			// next to the env file: a TempDir of a spec goes away after it
			file := filepath.Join(filepath.Dir(envFile), "root.crt")
			g.Ω(os.WriteFile(file, []byte(pemRoot+"\n"), 0o600)).To(Succeed())
			rootFile = file
		}
		return rootFile
	}
	// query runs a query through the proxy, on the port the example publishes, with TLS verified with the root of
	// the cluster: the keepers only accept TLS once they have their certificate
	query := func(ctx context.Context, g Gomega, sql string) string {
		connString := fmt.Sprintf("host=127.0.0.1 port=25432 user=postgres dbname=postgres password=%s "+
			"sslmode=verify-full sslrootcert=%s connect_timeout=5", suPassword, root(ctx, g))
		conn, err := pgx.Connect(ctx, connString)
		g.Ω(err).NotTo(HaveOccurred())
		defer func() { _ = conn.Close(ctx) }()
		var result string
		g.Ω(conn.QueryRow(ctx, sql).Scan(&result)).To(Succeed())
		return result
	}

	BeforeAll(func(ctx context.Context) {
		var err error
		composeFile, err = filepath.Abs(filepath.Join("..", "..", "examples", "compose", "compose.yaml"))
		Ω(err).NotTo(HaveOccurred())
		pgVersion := os.Getenv("PGVERSION")
		if pgVersion == "" {
			pgVersion = "18"
		}
		// the images of this build (make build-images, or CI), under the names of the example
		images := map[string]string{
			"api:latest": "api", "cli:latest": "cli", "sentinel:latest": "sentinel", "proxy:latest": "proxy",
			"keeper-" + pgVersion + ":latest": "keeper",
		}
		for local, name := range images {
			out, code := run(ctx, containerTool(), "tag", local, registry+name+":"+tag)
			Ω(code).To(Equal(0), out)
		}

		// the settings of example.env, with the images of this build
		example, err := os.ReadFile(filepath.Join(filepath.Dir(composeFile), "example.env"))
		Ω(err).NotTo(HaveOccurred())
		settings := string(example)
		for key, value := range map[string]string{
			"ORION_TAG": tag, "ORION_KEEPER_TAG": tag, "ORION_PG_SU_PASSWORD": suPassword,
		} {
			re := regexp.MustCompile(`(?m)^` + key + `=.*$`)
			Ω(re.MatchString(settings)).To(BeTrue(), "%s in example.env", key)
			settings = re.ReplaceAllString(settings, key+"="+value)
		}
		envFile = filepath.Join(GinkgoT().TempDir(), "e2e.env")
		Ω(os.WriteFile(envFile, []byte(settings), 0o600)).To(Succeed())

		DeferCleanup(func(ctx context.Context) {
			if CurrentSpecReport().Failed() || os.Getenv("ORION_TEST_KEEP") != "" {
				_, _ = compose(ctx, "ps", "--all")
				_, _ = compose(ctx, "logs", "--no-color", "--tail", "300")
			}
			if os.Getenv("ORION_TEST_KEEP") == "" {
				// also the volumes (with the profile of the cli, for its volume): the next run starts with a new CA and
				// new data
				_, _ = compose(ctx, "--profile", "cli", "down", "--volumes", "--remove-orphans")
			}
		}, NodeTimeout(3*time.Minute))
	}, NodeTimeout(5*time.Minute))

	It("starts", func(ctx context.Context) {
		out, code := compose(ctx, "up", "--detach", "--wait", "--wait-timeout", "180")
		Ω(code).To(Equal(0), out)
	}, NodeTimeout(5*time.Minute))

	It("bootstraps the api with orion-cli", func(ctx context.Context) {
		out, code := cli(ctx, "bootstrap", "--api-san", "api")
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("the bootstrap is done"))
	}, NodeTimeout(3*time.Minute))

	It("signs the certificates of the keepers", func(ctx context.Context) {
		// every keeper asks for a certificate when it starts
		Eventually(func(g Gomega) {
			out, code := cli(ctx, "pki", "sign", "--dry-run")
			g.Ω(code).To(Equal(0), out)
			g.Ω(regexp.MustCompile(`Keeper \S+ requested a certificate`).FindAllString(out, -1)).To(HaveLen(3), out)
		}).WithContext(ctx).WithTimeout(2 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
		out, code := cli(ctx, "pki", "sign")
		Ω(code).To(Equal(0), out)
		Ω(regexp.MustCompile(`Signed the certificate of keeper`).FindAllString(out, -1)).To(HaveLen(3), out)
	}, NodeTimeout(4*time.Minute))

	It("creates the cluster", func(ctx context.Context) {
		out, code := cli(ctx, "init", "--wait")
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("the cluster applied the change"))
		Eventually(func(g Gomega) {
			out, code := cli(ctx, "status")
			g.Ω(code).To(Equal(0), out)
			g.Ω(regexp.MustCompile(`(?m)^keeper\d\s+true\s`).FindAllString(out, -1)).To(HaveLen(3), out)
		}).WithContext(ctx).WithTimeout(3 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
	}, NodeTimeout(8*time.Minute))

	It("serves queries through the proxy", func(ctx context.Context) {
		// a new proxy forwards once the sentinel enabled it
		Eventually(func(g Gomega) {
			g.Ω(query(ctx, g, "select pg_is_in_recovery()::text")).To(Equal("false"))
		}).WithContext(ctx).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	}, NodeTimeout(3*time.Minute))

	It("changes a parameter with update --patch", func(ctx context.Context) {
		out, code := cli(ctx, "update", "--patch", "--wait", `{"pgParameters": {"work_mem": "8MB"}}`)
		Ω(code).To(Equal(0), out)
		Eventually(func(g Gomega) {
			g.Ω(query(ctx, g, "show work_mem")).To(Equal("8MB"))
		}).WithContext(ctx).WithTimeout(time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	}, NodeTimeout(5*time.Minute))

	It("fails over with failkeeper", func(ctx context.Context) {
		// failkeeper needs a standby that can take over: healthy, and converged after the spec change
		Eventually(func(g Gomega) {
			out, code := cli(ctx, "status", "--format", "json")
			g.Ω(code).To(Equal(0), out)
			var status apiv1.InfoCluster
			g.Ω(json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &status)).To(Succeed(), out)
			g.Ω(status.Keepers).To(HaveLen(3))
			for _, k := range status.Keepers {
				g.Ω(k.Healthy && k.PgHealthy && k.PgCurrentGeneration == k.PgWantedGeneration).To(BeTrue(), "keeper %s",
					k.UID)
			}
		}).WithContext(ctx).WithTimeout(3 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())

		old := primary(ctx, Default)
		out, code := cli(ctx, "failkeeper", old, "--wait", "--wait-timeout", "3m")
		Ω(code).To(Equal(0), out)
		Eventually(func(g Gomega) {
			g.Ω(primary(ctx, g)).NotTo(Equal(old))
			g.Ω(query(ctx, g, "select pg_is_in_recovery()::text")).To(Equal("false"))
		}).WithContext(ctx).WithTimeout(3 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
	}, NodeTimeout(8*time.Minute))
})
