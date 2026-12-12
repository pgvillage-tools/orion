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

package cmd

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pgvillage-tools/orion/internal/pki"
	client "github.com/pgvillage-tools/orion/pkg/api_client"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
	"github.com/spf13/cobra"
)

// The cli acts on every api of a cluster (#327): the apis publish themselves in the store (orion-cli apis), and the
// cli reaches each of them at its address, with its own client certificate.

const (
	// decimalBase and portBits parse a tcp port
	decimalBase = 10
	portBits    = 16
)

// clusterAPI is an api of the cluster, from the registry
type clusterAPI struct {
	address string
	host    string
	port    uint16
}

// clusterAPIs returns the apis of the cluster, from the registry of the api of apiClient
func clusterAPIs(apiClient client.Connection) ([]clusterAPI, error) {
	infos, code, err := apiClient.GetAPIs()
	if code == http.StatusNotFound {
		// an api from before the registry: only the api the cli talks to
		return nil, nil
	}
	if err != nil {
		return nil, apiError("failed to get the apis of the cluster", code, err)
	}
	apis := make([]clusterAPI, 0, len(infos))
	for _, info := range infos {
		host, portText, splitErr := net.SplitHostPort(info.Address)
		if splitErr != nil {
			return nil, fmt.Errorf("invalid address %q of an api in the store: %w", info.Address, splitErr)
		}
		port, parseErr := strconv.ParseUint(portText, decimalBase, portBits)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid port in the address %q of an api in the store: %w", info.Address,
				parseErr)
		}
		apis = append(apis, clusterAPI{address: info.Address, host: host, port: uint16(port)})
	}
	return apis, nil
}

// apiFailures collects the apis a step failed on, for one error at the end
type apiFailures struct {
	addresses []string
	errs      []error
}

func (f *apiFailures) add(api clusterAPI, err error) {
	stderr("The api at %s: %v", api.address, err)
	f.addresses = append(f.addresses, api.address)
	f.errs = append(f.errs, err)
}

// err returns nil without failures, else an error with what, for the apis it failed on
func (f *apiFailures) err(what string) error {
	if len(f.errs) == 0 {
		return nil
	}
	return fmt.Errorf("%s failed on %s: %w", what, strings.Join(f.addresses, ", "), errors.Join(f.errs...))
}

// pushClientCA gives every api of the cluster (from the registry of the api of apiClient) the api client
// intermediate in ca; an api that has it already keeps what it has
func pushClientCA(apiClient client.Connection, ca endpoints.APIClientCA) error {
	apis, err := clusterAPIs(apiClient)
	if err != nil {
		return err
	}
	var failures apiFailures
	for _, api := range apis {
		other, clientErr := newAPIClient(api.host, api.port)
		if clientErr != nil {
			failures.add(api, clientErr)
			continue
		}
		resp, code, putErr := other.PutAPIClientCA(ca)
		if putErr != nil {
			failures.add(api, apiError("it didn't take the api client intermediate", code, putErr))
			continue
		}
		stdout("The api at %s accepts client certificates of %d api client intermediate(s)", api.address,
			len(resp.Intermediates))
	}
	return failures.err("giving the api client intermediate to the apis")
}

// renewOtherAPIs renews online the certificate of every api of the cluster that isn't signed by intermediate yet,
// after a renewal of the server intermediate
func renewOtherAPIs(c *cobra.Command, files pki.TLSFiles, intermediate *x509.Certificate, validity time.Duration,
	algorithm oriontls.KeyAlgorithm, passphrase []byte) error {
	apiClient, err := defaultAPIClient()
	if err != nil {
		return err
	}
	apis, err := clusterAPIs(apiClient)
	if err != nil {
		return err
	}
	var failures apiFailures
	for _, api := range apis {
		current, certErr := trustedAPICertificate(c, files, api.host, api.port)
		if certErr != nil {
			failures.add(api, certErr)
			continue
		}
		if current.CheckSignatureFrom(intermediate) == nil {
			continue
		}
		sans := append([]string{api.host}, pkiRenewIntermediateOpts.apiSANs...)
		if renewErr := renewAPIOnline(c, files, api.host, api.port, sans, validity, algorithm, passphrase,
			nil); renewErr != nil {
			failures.add(api, renewErr)
		}
	}
	if err = failures.err("renewing the certificates of the other apis"); err != nil {
		return fmt.Errorf("%w; once they are reachable, renew them with orion-cli pki renew api --all", err)
	}
	return nil
}

// renewAllAPIsOnline renews online the certificate of every api of the cluster
func renewAllAPIsOnline(c *cobra.Command, files pki.TLSFiles, validity time.Duration,
	algorithm oriontls.KeyAlgorithm, passphrase []byte) error {
	apiClient, err := defaultAPIClient()
	if err != nil {
		return err
	}
	apis, err := clusterAPIs(apiClient)
	if err != nil {
		return err
	}
	if len(apis) == 0 {
		return errors.New("there are no apis in the store (orion-cli apis): renew the api of --host without --all")
	}
	var failures apiFailures
	for _, api := range apis {
		sans := append([]string{api.host}, pkiRenewAPIOpts.apiSANs...)
		if renewErr := renewAPIOnline(c, files, api.host, api.port, sans, validity, algorithm, passphrase,
			nil); renewErr != nil {
			failures.add(api, renewErr)
		}
	}
	return failures.err("renewing the certificates of the apis")
}

var cmdPKISync = &cobra.Command{
	Use:   "sync",
	RunE:  runPKISync,
	Args:  cobra.NoArgs,
	Short: "Give every api of the cluster the current api client intermediate",
	Long: `Give every api of the cluster (orion-cli apis) the current api client intermediate of the cli in
--pki-dir, with the root to check it. An api that has it already keeps what it has; another one
accepts client certificates of it next to the one it has.

pki renew intermediate api-clients does this itself; use this command when an api was unreachable
then. It needs no passphrase: only certificates go to the apis.`,
}

func init() {
	cmdPKI.AddCommand(cmdPKISync)
}

func runPKISync(_ *cobra.Command, _ []string) error {
	files, err := cliTLSFiles()
	if err != nil {
		return err
	}
	intermediate, root, err := pki.CurrentIntermediate(filepath.Dir(files.CertFile), pki.APIClientIntermediate)
	if err != nil {
		return err
	}
	apiClient, err := defaultAPIClient()
	if err != nil {
		return err
	}
	return pushClientCA(apiClient, endpoints.APIClientCA{Intermediate: intermediate, Root: root})
}
