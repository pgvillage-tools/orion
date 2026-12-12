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

package pki

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

// The join (#327): an api that bootstraps while another api has the PKI of the cluster joins that PKI. It makes its
// key and a certificate request; the cli signs it with the server intermediate, and gives the api the root and the
// api client intermediate. No CA key leaves the cli. See docs/api/bootstrap-design.md, "Several apis".

// SignJoinRequestOptions are the options of SignJoinRequest
type SignJoinRequestOptions struct {
	// CLIDir is the directory of the cli, with the CA directory
	CLIDir string
	// CAPassphrase decrypts the private key of the server intermediate
	CAPassphrase []byte
	// Request is the PEM encoded certificate request of the api that joins
	Request []byte
	// APISANs are added to the names in the request
	APISANs []string
	// LeafExpiry is the validity of the certificate (oriontls.DefaultExpiry when not set)
	LeafExpiry time.Duration
}

// JoinMaterial is what the cli gives an api that joins: its certificate, and what it trusts
type JoinMaterial struct {
	// Chain is the certificate of the api followed by the server intermediate, PEM encoded: what the api serves
	Chain []byte
	// Root is the root, PEM encoded: the api checks the chain with it, and that it is the root of the PKI
	Root []byte
	// ClientCA is the api client intermediate (and the one it replaced, while that is valid), PEM encoded: the
	// client certificates the api accepts
	ClientCA []byte
	// Certificate is the new certificate of the api
	Certificate *x509.Certificate
	// SANs are the names on the new certificate
	SANs []string
}

// errNoSANs is returned for a join request without any name for the api certificate
var errNoSANs = errors.New("the certificate request has no names: the api detects its names, or pass --api-san")

// SignJoinRequest signs the certificate request of an api that joins the PKI in opts.CLIDir, with the names in the
// request and opts.APISANs, and returns the certificate with what the api must trust
func SignJoinRequest(opts SignJoinRequestOptions) (*JoinMaterial, error) {
	request, err := parseAPIRequest(opts.Request)
	if err != nil {
		return nil, err
	}
	if opts.LeafExpiry == 0 {
		opts.LeafExpiry = oriontls.DefaultExpiry
	}
	sans := requestSANs(request, opts.APISANs)
	if len(sans) == 0 {
		return nil, errNoSANs
	}
	intermediate, err := LoadIntermediate(opts.CLIDir, ServerIntermediate, opts.CAPassphrase)
	if err != nil {
		return nil, err
	}
	root, err := os.ReadFile(filepath.Join(opts.CLIDir, CLICADir, rootName+crtExt))
	if err != nil {
		return nil, fmt.Errorf("the root is not in %s: only the cli that created the CA (pki init or bootstrap) "+
			"has it: %w", filepath.Join(opts.CLIDir, CLICADir), err)
	}
	clientCA, err := apiClientCA(opts.CLIDir, time.Now())
	if err != nil {
		return nil, err
	}
	cert, err := signAPICert(request, intermediate, sans, opts.LeafExpiry)
	if err != nil {
		return nil, err
	}
	return &JoinMaterial{
		Chain:       append(append([]byte{}, cert.PEM...), intermediate.Cert.PEM...),
		Root:        root,
		ClientCA:    clientCA,
		Certificate: cert.X509(),
		SANs:        sans,
	}, nil
}

// requestSANs returns the names in request (DNS names and IP addresses) and extra, without duplicates, in order
func requestSANs(request *x509.CertificateRequest, extra []string) []string {
	var sans []string
	add := func(name string) {
		if name != "" && !slices.Contains(sans, name) {
			sans = append(sans, name)
		}
	}
	for _, name := range request.DNSNames {
		add(name)
	}
	for _, ip := range request.IPAddresses {
		add(ip.String())
	}
	for _, name := range extra {
		if ip := net.ParseIP(name); ip != nil {
			name = ip.String()
		}
		add(name)
	}
	return sans
}

// apiClientCA returns the api client intermediate of the cli in cliDir, followed by the one it replaced
// (PreviousIntermediateFile) while that is valid at now, PEM encoded: what the other apis accept too
func apiClientCA(cliDir string, now time.Time) ([]byte, error) {
	dir := intermediateDir(cliDir, APIClientIntermediate)
	current, err := os.ReadFile(filepath.Join(dir, caName+crtExt))
	if err != nil {
		return nil, fmt.Errorf("failed to read the api client intermediate: %w", err)
	}
	previousFile := filepath.Join(dir, PreviousIntermediateFile)
	_, previous, err := LoadCertPool(previousFile)
	if errors.Is(err, fs.ErrNotExist) {
		return current, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", previousFile, err)
	}
	if len(previous) == 0 || now.After(previous[0].NotAfter) {
		return current, nil
	}
	data, err := os.ReadFile(previousFile)
	if err != nil {
		return nil, err
	}
	return append(append([]byte{}, current...), data...), nil
}

// WriteJoinedAPIFiles writes the files of an api that joined to dir: its certificate with the server intermediate
// (chain), its private key, and the api client intermediates it accepts (clientCA)
func WriteJoinedAPIFiles(dir string, chain, key, clientCA []byte) error {
	return writeFiles([]file{
		{path: filepath.Join(dir, APIServerCertFile), data: chain},
		{path: filepath.Join(dir, APIServerKeyFile), data: key, private: true},
		{path: filepath.Join(dir, APIClientCAFile), data: clientCA},
	})
}

// CurrentIntermediate returns the certificate of the intermediate name in the CA directory of cliDir and the root,
// PEM encoded: what an api needs to take that intermediate (pki sync)
func CurrentIntermediate(cliDir, name string) (intermediate, root []byte, err error) {
	if intermediate, err = os.ReadFile(filepath.Join(intermediateDir(cliDir, name), caName+crtExt)); err != nil {
		return nil, nil, fmt.Errorf("failed to read the intermediate %s: %w", name, err)
	}
	if root, err = os.ReadFile(filepath.Join(cliDir, CLICADir, rootName+crtExt)); err != nil {
		return nil, nil, fmt.Errorf("the root is not in %s: only the cli that created the CA (pki init or "+
			"bootstrap) has it: %w", filepath.Join(cliDir, CLICADir), err)
	}
	return intermediate, root, nil
}
