// Copyright 2026 PgVillage
// Copyright 2016 Sorint.lab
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

package common

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"sync"
	"time"
)

// NewTLSConfig returns a freshly initialized TLSConfig resource
func NewTLSConfig(certFile, keyFile, caFile string, insecureSkipVerify bool) (*tls.Config, error) {
	tlsConfig := tls.Config{}

	// Populate root CA certs
	if caFile != "" {
		pemBytes, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		certsLoaded := 0
		for {
			var block *pem.Block
			block, pemBytes = pem.Decode(pemBytes)
			if block == nil {
				break
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			roots.AddCert(cert)
			certsLoaded++
		}
		if certsLoaded == 0 {
			return nil, fmt.Errorf("no valid certificates found in CA file %q", caFile)
		}

		tlsConfig.RootCAs = roots
	}
	// Populate keypair
	// both must be defined
	if certFile != "" && keyFile != "" {
		reloader, err := newKeyPairReloader(certFile, keyFile)
		if err != nil {
			return nil, err
		}
		tlsConfig.Certificates = []tls.Certificate{*reloader.cert}
		// a renewed client certificate is used from the next connection on, without a restart
		tlsConfig.GetClientCertificate = reloader.clientCertificate
	}

	tlsConfig.InsecureSkipVerify = insecureSkipVerify

	return &tlsConfig, nil
}

// fileVersion is what tells that a file changed: its modification time and size
type fileVersion struct {
	modTime time.Time
	size    int64
}

func versionOf(path string) (fileVersion, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileVersion{}, err
	}
	return fileVersion{modTime: info.ModTime(), size: info.Size()}, nil
}

// keyPairReloader holds a key pair, and loads it again from its files when they changed
type keyPairReloader struct {
	certFile, keyFile string

	mu       sync.Mutex
	cert     *tls.Certificate
	versions [2]fileVersion
}

func newKeyPairReloader(certFile, keyFile string) (*keyPairReloader, error) {
	r := &keyPairReloader{certFile: certFile, keyFile: keyFile}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

// load loads the key pair; the caller holds the mutex (or is the constructor)
func (r *keyPairReloader) load() error {
	versions, err := r.currentVersions()
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return err
	}
	r.cert, r.versions = &cert, versions
	return nil
}

func (r *keyPairReloader) currentVersions() ([2]fileVersion, error) {
	var versions [2]fileVersion
	for i, path := range []string{r.certFile, r.keyFile} {
		v, err := versionOf(path)
		if err != nil {
			return versions, err
		}
		versions[i] = v
	}
	return versions, nil
}

// clientCertificate returns the key pair, loaded again when its files changed. When they can't be loaded (e.g. the
// certificate was written, the key not yet), it returns the key pair it has, and tries again on the next connection.
func (r *keyPairReloader) clientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if versions, err := r.currentVersions(); err == nil && versions != r.versions {
		_ = r.load()
	}
	return r.cert, nil
}
