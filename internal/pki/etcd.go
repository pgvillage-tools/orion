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

package pki

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

// The certificates of etcd (#326): the cli issues them as files, because a component needs its etcd client
// certificate before it can reach the store. The server certificates of etcd are signed by the server intermediate,
// the client certificates by the etcd client intermediate: etcd only trusts that one for its clients, so a client
// certificate of the api or of PostgreSQL can't log in to etcd.

const (
	// EtcdClientIntermediate is the name of the intermediate that signs the client certificates for etcd
	EtcdClientIntermediate = "etcd-clients"
	// EtcdServerName is the CommonName of the server certificates of etcd
	EtcdServerName = "orion-etcd"

	// EtcdServer is the kind of an issued etcd server certificate
	EtcdServer = "etcd-server"
	// EtcdClient is the kind of an issued etcd client certificate
	EtcdClient = "etcd-client"

	// EtcdServerCertFile holds the server certificate of an etcd member, followed by the server intermediate
	// (--cert-file, and --peer-cert-file)
	EtcdServerCertFile = "server.crt"
	// EtcdServerKeyFile holds the private key of the server certificate of an etcd member (--key-file and
	// --peer-key-file)
	EtcdServerKeyFile = "server.key"
	// EtcdClientCAFile holds the etcd client intermediate: etcd only accepts client certificates signed by it
	// (--trusted-ca-file)
	EtcdClientCAFile = "client-ca.crt"
	// EtcdClientCertFile holds the client certificate of a component, followed by the etcd client intermediate
	// (--store-cert-file)
	EtcdClientCertFile = "tls.crt"
	// EtcdClientKeyFile holds the private key of the client certificate of a component (--store-key)
	EtcdClientKeyFile = "tls.key"
	// EtcdRootFile holds the root, to verify etcd (--store-ca-file) and the peers of etcd (--peer-trusted-ca-file)
	EtcdRootFile = "ca.crt"

	// IssuedDir is the directory (below the cli directory) with a copy of every certificate the cli issued, in a
	// directory per kind, as <name>.crt
	IssuedDir = "issued"
)

// DefaultEtcdServerSANs are always added to the server certificate of etcd, for etcdctl and the components on the
// host of the member
var DefaultEtcdServerSANs = DefaultAPISANs

// issuedName is what the name of an issued certificate may be: it is a file name, and for a client certificate its
// CommonName
var issuedName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// IssueOptions are the options of IssueEtcdServer and IssueEtcdClient
type IssueOptions struct {
	// CLIDir is the directory of the cli, with the CA directory
	CLIDir string
	// CAPassphrase decrypts the private keys of the intermediates (and of the root, to create the etcd client
	// intermediate)
	CAPassphrase []byte
	// Name is the name of the certificate: the etcd member for a server certificate, the component (its CommonName)
	// for a client certificate
	Name string
	// SANs are the extra names of a server certificate; its Name and DefaultEtcdServerSANs are always on it
	SANs []string
	// OutDir is the directory the files are written to
	OutDir string
	// Force overwrites files that exist in OutDir
	Force bool
	// LeafExpiry is the validity of the certificate (oriontls.DefaultExpiry when not set)
	LeafExpiry time.Duration
	// IntermediateExpiry is the validity of the etcd client intermediate, when it is created
	IntermediateExpiry time.Duration
	// KeyAlgorithm of the new key (oriontls.DefaultKeyAlgorithm when not set)
	KeyAlgorithm oriontls.KeyAlgorithm
}

// Issued is the result of IssueEtcdServer and IssueEtcdClient
type Issued struct {
	// Certificate is the new certificate
	Certificate *x509.Certificate
	// Files are the files written to OutDir
	Files []string
	// Tracked is the copy of the certificate in the cli directory
	Tracked string
	// CreatedIntermediate is true when the etcd client intermediate was created
	CreatedIntermediate bool
}

// errIssue is an issue that can't be done
var errIssue = errors.New("cannot issue the certificate")

func (o *IssueOptions) check(kind string) error {
	if !issuedName.MatchString(o.Name) {
		return fmt.Errorf("%w: invalid name %q (letters, digits, '.', '_' and '-', starting with a letter or digit)",
			errIssue, o.Name)
	}
	if o.OutDir == "" {
		return fmt.Errorf("%w: no directory for the files", errIssue)
	}
	if o.LeafExpiry == 0 {
		o.LeafExpiry = oriontls.DefaultExpiry
	}
	if o.KeyAlgorithm == "" {
		o.KeyAlgorithm = oriontls.DefaultKeyAlgorithm
	}
	if kind == EtcdClient && len(o.SANs) > 0 {
		return fmt.Errorf("%w: a client certificate has no names", errIssue)
	}
	return nil
}

// checkNotExists returns an error when one of files exists, unless force
func checkNotExists(files []file, force bool) error {
	if force {
		return nil
	}
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			return fmt.Errorf("%w: %s exists (overwrite it with --force)", errIssue, f.path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// TrackedFile returns the copy of the issued certificate name of kind in the cli directory cliDir
func TrackedFile(cliDir, kind, name string) string {
	return filepath.Join(cliDir, IssuedDir, kind, name+crtExt)
}

// IssueEtcdServer makes a private key and a server certificate for the etcd member opts.Name, signed by the server
// intermediate, for its name, opts.SANs and DefaultEtcdServerSANs. It can also be used for the peer connections, so
// it is a client certificate too. It writes EtcdServerCertFile, EtcdServerKeyFile, EtcdClientCAFile and EtcdRootFile
// to opts.OutDir, and a copy of the certificate to TrackedFile. The etcd client intermediate is created when the PKI
// doesn't have it yet.
func IssueEtcdServer(opts IssueOptions) (*Issued, error) {
	if err := opts.check(EtcdServer); err != nil {
		return nil, err
	}
	server, err := LoadIntermediate(opts.CLIDir, ServerIntermediate, opts.CAPassphrase)
	if err != nil {
		return nil, err
	}
	clients, created, err := loadOrCreateIntermediate(opts.CLIDir, EtcdClientIntermediate, opts.CAPassphrase,
		opts.IntermediateExpiry)
	if err != nil {
		return nil, err
	}
	root, err := os.ReadFile(filepath.Join(opts.CLIDir, CLICADir, rootName+crtExt))
	if err != nil {
		return nil, fmt.Errorf("the root is not in %s: %w", filepath.Join(opts.CLIDir, CLICADir), err)
	}
	sans := uniqueValues(append(append([]string{opts.Name}, opts.SANs...), DefaultEtcdServerSANs...))
	leaf, err := IssueLeaf(server, LeafRequest{
		Subject:        server.Cert.Subject.SetCommonName(EtcdServerName),
		ExtKeyUsage:    []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		AlternateNames: sans,
		Expiry:         opts.LeafExpiry,
		KeyAlgorithm:   opts.KeyAlgorithm,
	})
	if err != nil {
		return nil, err
	}
	files := []file{
		{path: filepath.Join(opts.OutDir, EtcdServerCertFile),
			data: append(append([]byte{}, leaf.Cert.PEM...), server.Cert.PEM...)},
		{path: filepath.Join(opts.OutDir, EtcdServerKeyFile), data: leaf.PrivateKey.PEM, private: true},
		{path: filepath.Join(opts.OutDir, EtcdClientCAFile), data: clients.Cert.PEM},
		{path: filepath.Join(opts.OutDir, EtcdRootFile), data: root},
	}
	return writeIssued(opts, EtcdServer, leaf, files, created)
}

// IssueEtcdClient makes a private key and a client certificate for the component opts.Name (its CommonName), signed
// by the etcd client intermediate. It writes EtcdClientCertFile, EtcdClientKeyFile and EtcdRootFile to opts.OutDir,
// and a copy of the certificate to TrackedFile. The etcd client intermediate is created when the PKI doesn't have it
// yet.
func IssueEtcdClient(opts IssueOptions) (*Issued, error) {
	if err := opts.check(EtcdClient); err != nil {
		return nil, err
	}
	clients, created, err := loadOrCreateIntermediate(opts.CLIDir, EtcdClientIntermediate, opts.CAPassphrase,
		opts.IntermediateExpiry)
	if err != nil {
		return nil, err
	}
	root, err := os.ReadFile(filepath.Join(opts.CLIDir, CLICADir, rootName+crtExt))
	if err != nil {
		return nil, fmt.Errorf("the root is not in %s: %w", filepath.Join(opts.CLIDir, CLICADir), err)
	}
	leaf, err := IssueLeaf(clients, LeafRequest{
		Subject:      clients.Cert.Subject.SetCommonName(opts.Name),
		ExtKeyUsage:  oriontls.DefaultClientExtKeyUsages,
		Expiry:       opts.LeafExpiry,
		KeyAlgorithm: opts.KeyAlgorithm,
	})
	if err != nil {
		return nil, err
	}
	files := []file{
		{path: filepath.Join(opts.OutDir, EtcdClientCertFile),
			data: append(append([]byte{}, leaf.Cert.PEM...), clients.Cert.PEM...)},
		{path: filepath.Join(opts.OutDir, EtcdClientKeyFile), data: leaf.PrivateKey.PEM, private: true},
		{path: filepath.Join(opts.OutDir, EtcdRootFile), data: root},
	}
	return writeIssued(opts, EtcdClient, leaf, files, created)
}

// writeIssued writes files and the copy of the certificate in leaf to TrackedFile
func writeIssued(opts IssueOptions, kind string, leaf oriontls.Pair, files []file, created bool) (*Issued, error) {
	if err := checkNotExists(files, opts.Force); err != nil {
		return nil, err
	}
	if err := writeFiles(files); err != nil {
		return nil, err
	}
	tracked := TrackedFile(opts.CLIDir, kind, opts.Name)
	if err := oriontls.WriteFile(tracked, leaf.Cert.PEM, false); err != nil {
		return nil, fmt.Errorf("failed to keep a copy of the certificate: %w", err)
	}
	issued := &Issued{Certificate: leaf.Cert.X509(), Tracked: tracked, CreatedIntermediate: created}
	for _, f := range files {
		issued.Files = append(issued.Files, f.path)
	}
	return issued, nil
}

// IssuedFiles returns the copies of the certificates the cli in cliDir issued, relative to cliDir
func IssuedFiles(cliDir string) ([]string, error) {
	var files []string
	for _, kind := range []string{EtcdServer, EtcdClient} {
		matches, err := filepath.Glob(filepath.Join(cliDir, IssuedDir, kind, "*"+crtExt))
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			rel, relErr := filepath.Rel(cliDir, m)
			if relErr != nil {
				return nil, relErr
			}
			files = append(files, rel)
		}
	}
	return files, nil
}
