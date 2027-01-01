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

package cmd

import (
	"crypto/x509"
	"fmt"
	"path/filepath"
	"time"

	"github.com/pgvillage-tools/orion/internal/pki"
	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
	"github.com/spf13/cobra"
)

var cmdPKIIssue = &cobra.Command{
	Use:   "issue",
	Short: "Issue the certificates of etcd",
	Long: `Issue the server certificates of the etcd members and the client certificates of the components
for etcd, as files.

The components need their etcd client certificate before they can reach the store, so these
certificates can't go through the store like those of PostgreSQL: the cli makes the private key and
the certificate, and writes them to --out. Copy them to the host that needs them.

The cli keeps a copy of every certificate it issued in the issued directory of --pki-dir, so
` + "`orion-cli pki list`" + ` shows them and when they expire.`,
}

var cmdPKIIssueEtcdServer = &cobra.Command{
	Use:   "etcd-server NAME",
	RunE:  runPKIIssue(pki.EtcdServer),
	Args:  cobra.ExactArgs(1),
	Short: "Issue the server certificate of an etcd member",
	Long: `Issue the server certificate of the etcd member NAME, signed by the server intermediate, for
NAME, the names in --san, localhost, 127.0.0.1 and ::1. It can also be used for the connections
between the members (peer TLS).

The files in --out (default: ./NAME):

  server.crt     the certificate and the server intermediate  (--cert-file, --peer-cert-file)
  server.key     its private key                              (--key-file, --peer-key-file)
  client-ca.crt  the etcd client intermediate: etcd only      (--trusted-ca-file, with
                 accepts client certificates signed by it      --client-cert-auth)
  ca.crt         the root, to verify the other members        (--peer-trusted-ca-file)

The names in --advertise-client-urls (and --initial-advertise-peer-urls) of the member must be on
its certificate. The etcd client intermediate is created (signed by the root) when the PKI doesn't
have it yet.`,
}

var cmdPKIIssueEtcdClient = &cobra.Command{
	Use:   "etcd-client NAME",
	RunE:  runPKIIssue(pki.EtcdClient),
	Args:  cobra.ExactArgs(1),
	Short: "Issue a client certificate for etcd",
	Long: `Issue a client certificate for etcd with the common name NAME (e.g. orion-keeper), signed by the
etcd client intermediate. Only etcd trusts that intermediate, so the certificate can't be used to log
in to the api, or to PostgreSQL.

The files in --out (default: ./NAME):

  tls.crt  the certificate and the etcd client intermediate  (--store-cert-file)
  tls.key  its private key                                   (--store-key)
  ca.crt   the root, to verify etcd                          (--store-ca-file)

The etcd client intermediate is created (signed by the root) when the PKI doesn't have it yet.`,
}

var pkiIssueOpts struct {
	out                  string
	sans                 []string
	force                bool
	leafValidity         string
	intermediateValidity string
	keyAlgorithm         string
	caPassphraseFile     string
}

func init() {
	for _, c := range []*cobra.Command{cmdPKIIssueEtcdServer, cmdPKIIssueEtcdClient} {
		flags := c.Flags()
		flags.StringVarP(&pkiIssueOpts.out, "out", "o", "", "directory to write the files to (default: ./NAME)")
		flags.BoolVar(&pkiIssueOpts.force, "force", false, "overwrite existing files")
		flags.StringVar(&pkiIssueOpts.leafValidity, "leaf-validity", "1y",
			"validity of the certificate (e.g. 1y, 90d, 2160h)")
		flags.StringVar(&pkiIssueOpts.intermediateValidity, "intermediate-validity", "3y",
			"validity of the etcd client intermediate, when it is created (e.g. 3y, 1000d)")
		flags.StringVar(&pkiIssueOpts.keyAlgorithm, "key-algorithm", string(oriontls.DefaultKeyAlgorithm),
			"algorithm of the private key ("+keyAlgorithmNames()+")")
		flags.StringVar(&pkiIssueOpts.caPassphraseFile, "ca-passphrase-file", "",
			"file with the passphrase for the CA keys (- for stdin; default: "+envCAPassphrase+", else a prompt)")
		cmdPKIIssue.AddCommand(c)
	}
	cmdPKIIssueEtcdServer.Flags().StringSliceVar(&pkiIssueOpts.sans, "san", nil,
		"extra name or ip address of the member (can be repeated)")
	cmdPKI.AddCommand(cmdPKIIssue)
}

// issueOptions converts the flags to the options of kind, for the certificate name
func issueOptions(cliDir, kind, name string) (pki.IssueOptions, error) {
	opts := pki.IssueOptions{
		CLIDir:       cliDir,
		Name:         name,
		OutDir:       pkiIssueOpts.out,
		Force:        pkiIssueOpts.force,
		KeyAlgorithm: oriontls.KeyAlgorithm(pkiIssueOpts.keyAlgorithm),
	}
	if kind == pki.EtcdServer {
		opts.SANs = pkiIssueOpts.sans
	}
	var err error
	if opts.OutDir == "" {
		opts.OutDir = name
	}
	if opts.OutDir, err = pki.ExpandHome(opts.OutDir); err != nil {
		return opts, err
	}
	if opts.LeafExpiry, err = pki.ParseValidity(pkiIssueOpts.leafValidity); err != nil {
		return opts, fmt.Errorf("--leaf-validity: %w", err)
	}
	if opts.IntermediateExpiry, err = pki.ParseValidity(pkiIssueOpts.intermediateValidity); err != nil {
		return opts, fmt.Errorf("--intermediate-validity: %w", err)
	}
	return opts, nil
}

func runPKIIssue(kind string) func(*cobra.Command, []string) error {
	return func(_ *cobra.Command, args []string) error {
		files, err := cliTLSFiles()
		if err != nil {
			return err
		}
		opts, err := issueOptions(filepath.Dir(files.CertFile), kind, args[0])
		if err != nil {
			return fmt.Errorf("invalid options: %w", err)
		}
		if opts.CAPassphrase, err = existingCAPassphrase(pkiIssueOpts.caPassphraseFile); err != nil {
			return err
		}
		issue := pki.IssueEtcdClient
		if kind == pki.EtcdServer {
			issue = pki.IssueEtcdServer
		}
		issued, err := issue(opts)
		if err != nil {
			return err
		}
		if issued.CreatedIntermediate {
			stdout("Created the intermediate %s in %s", pki.EtcdClientIntermediate,
				filepath.Join(opts.CLIDir, pki.CLICADir, pki.EtcdClientIntermediate))
		}
		c := issued.Certificate
		names := ""
		if kind == pki.EtcdServer {
			names = fmt.Sprintf(" for %v", append(append([]string{}, c.DNSNames...), ipStrings(c)...))
		}
		stdout("Issued the %s certificate %s%s: valid until %s (serial %x)", kind, opts.Name, names,
			c.NotAfter.Format(time.RFC3339), c.SerialNumber)
		stdout("Wrote %s: copy them to the host that needs them", filepath.Clean(opts.OutDir))
		return nil
	}
}

// ipStrings returns the ip addresses on c
func ipStrings(c *x509.Certificate) []string {
	var ips []string
	for _, ip := range c.IPAddresses {
		ips = append(ips, ip.String())
	}
	return ips
}
