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
	"os"
	"path/filepath"
	"time"

	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

// The server certificates of PostgreSQL (#326): a keeper makes its key and a certificate request, the cli signs it
// with the postgres intermediate. A separate intermediate, so a certificate of a keeper is never one of the api.

const (
	// PostgresIntermediate is the name of the intermediate that signs the server certificates of PostgreSQL
	PostgresIntermediate = "postgres"
	// PostgresServerName is the CommonName of the server certificates of PostgreSQL
	PostgresServerName = "orion-postgres"
)

// LoadOrCreatePostgresIntermediate loads the postgres intermediate from the CA directory in cliDir, and creates it,
// signed by the root, when the PKI doesn't have it yet (it was made before #326). created is true then.
func LoadOrCreatePostgresIntermediate(cliDir string, passphrase []byte, expiry time.Duration) (
	pair oriontls.Pair, created bool, err error) {
	return loadOrCreateIntermediate(cliDir, PostgresIntermediate, passphrase, expiry)
}

// loadOrCreateIntermediate loads the intermediate name from the CA directory in cliDir, and creates it, signed by the
// root, when the PKI doesn't have it yet: the intermediates that came after pki init and bootstrap are made when they
// are first needed. created is true then.
func loadOrCreateIntermediate(cliDir, name string, passphrase []byte, expiry time.Duration) (
	pair oriontls.Pair, created bool, err error) {
	pair, err = LoadIntermediate(cliDir, name, passphrase)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return pair, false, err
	}
	root, err := loadRoot(cliDir, passphrase)
	if err != nil {
		return oriontls.Pair{}, false, err
	}
	dir := intermediateDir(cliDir, name)
	intermediate := oriontls.Intermediate{Cert: oriontls.Pair{
		Cert:       oriontls.Cert{Expiry: expiry, Path: filepath.Join(dir, caName+crtExt)},
		PrivateKey: oriontls.PrivateKey{Path: filepath.Join(dir, caName+keyExt), Passphrase: passphrase},
	}}
	if err = intermediate.InitializeIntermediate(name, root); err != nil {
		return oriontls.Pair{}, false, fmt.Errorf("failed to create the intermediate %s: %w", name, err)
	}
	return intermediate.Cert, true, nil
}

// SignPostgresRequestOptions are the options of SignPostgresRequest
type SignPostgresRequestOptions struct {
	// CLIDir is the directory of the cli, with the CA directory
	CLIDir string
	// CAPassphrase decrypts the private keys of the postgres intermediate (and of the root, to create it)
	CAPassphrase []byte
	// Request is the PEM encoded certificate request of the keeper
	Request []byte
	// LeafExpiry is the validity of the certificate (oriontls.DefaultExpiry when not set)
	LeafExpiry time.Duration
	// IntermediateExpiry is the validity of the postgres intermediate, when it is created
	// (oriontls.DefaultIntermediateExpiry when not set)
	IntermediateExpiry time.Duration
}

// SignedPostgresRequest is the result of SignPostgresRequest
type SignedPostgresRequest struct {
	// Chain is the certificate followed by the postgres intermediate, PEM encoded: what PostgreSQL serves
	Chain []byte
	// Root is the root, PEM encoded: what clients verify the chain with
	Root []byte
	// Certificate is the new certificate
	Certificate *x509.Certificate
	// SANs are the names on the certificate: the names in the request
	SANs []string
	// CreatedIntermediate is true when the postgres intermediate was created for this request
	CreatedIntermediate bool
}

// ParsePostgresRequest parses the PEM encoded certificate request of a keeper, checks it, and returns it with its
// names
func ParsePostgresRequest(data []byte) (*x509.CertificateRequest, []string, error) {
	request, err := parseRequest(data, PostgresServerName)
	if err != nil {
		return nil, nil, err
	}
	sans := requestSANs(request, nil)
	if len(sans) == 0 {
		return nil, nil, errors.New("the certificate request has no names")
	}
	return request, sans, nil
}

// SignPostgresRequest signs the certificate request of a keeper with the postgres intermediate in opts.CLIDir, for
// the names in the request. It creates the intermediate when the PKI doesn't have it yet.
func SignPostgresRequest(opts SignPostgresRequestOptions) (*SignedPostgresRequest, error) {
	request, sans, err := ParsePostgresRequest(opts.Request)
	if err != nil {
		return nil, err
	}
	if opts.LeafExpiry == 0 {
		opts.LeafExpiry = oriontls.DefaultExpiry
	}
	intermediate, created, err := LoadOrCreatePostgresIntermediate(opts.CLIDir, opts.CAPassphrase,
		opts.IntermediateExpiry)
	if err != nil {
		return nil, err
	}
	root, err := os.ReadFile(filepath.Join(opts.CLIDir, CLICADir, rootName+crtExt))
	if err != nil {
		return nil, fmt.Errorf("the root is not in %s: %w", filepath.Join(opts.CLIDir, CLICADir), err)
	}
	cert, err := signServerCert(request, intermediate, PostgresServerName, sans, opts.LeafExpiry)
	if err != nil {
		return nil, err
	}
	return &SignedPostgresRequest{
		Chain:               append(append([]byte{}, cert.PEM...), intermediate.Cert.PEM...),
		Root:                root,
		Certificate:         cert.X509(),
		SANs:                sans,
		CreatedIntermediate: created,
	}, nil
}
