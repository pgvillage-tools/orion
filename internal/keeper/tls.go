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
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	cluster "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/common"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/logging"
	"github.com/pgvillage-tools/orion/internal/pki"
	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

// The server certificate of PostgreSQL (#326). The keeper makes its own key and puts a certificate request in the
// store, with the names it needs; the cli signs it (orion-cli pki sign) and the api puts the certificate back. The
// keeper installs it in its TLS directory, sets the ssl parameters, and reloads PostgreSQL. It asks again when a name
// is missing from its certificate, or at 2/3 of its validity. The private key never leaves the host.

const (
	// tlsCertFile is the certificate of PostgreSQL followed by the postgres intermediate (ssl_cert_file)
	tlsCertFile = "server.crt"
	// tlsKeyFile is its private key (ssl_key_file)
	tlsKeyFile = "server.key"
	// tlsRootFile is the root of the PKI (ssl_ca_file): what clients and the other keepers verify with
	tlsRootFile = "root.crt"
	// tlsRequestKeyFile is the private key of the pending certificate request
	tlsRequestKeyFile = "request.key"

	// renewNumerator / renewDenominator of its validity is when the keeper asks for a new certificate
	renewNumerator   = 2
	renewDenominator = 3
	// lookupTimeout bounds the lookup of the fully qualified name of the host
	lookupTimeout = 2 * time.Second
)

// the functions that detect the names of the host; the unit tests replace them
var (
	hostname       = os.Hostname
	interfaceAddrs = net.InterfaceAddrs
	lookupCNAME    = net.DefaultResolver.LookupCNAME
)

// errChain is a signed certificate in the store that the keeper doesn't install
var errChain = errors.New("invalid certificate")

// tlsDir returns the directory with the key and the certificates of PostgreSQL
func (p *PostgresKeeper) tlsDir() string {
	if p.cfg != nil && p.cfg.PGTLSDir != "" {
		return p.cfg.PGTLSDir
	}
	return filepath.Join(p.dataDir, "tls")
}

func (p *PostgresKeeper) tlsFile(name string) string {
	return filepath.Join(p.tlsDir(), name)
}

// certificateRequests returns the store of the certificate requests when the keeper manages the certificate of
// PostgreSQL: with --pg-tls, and a store that holds them (not the kubernetes store)
func (p *PostgresKeeper) certificateRequests() (consensus.CertificateRequests, bool) {
	if p.cfg == nil || !p.cfg.PGTLS {
		return nil, false
	}
	requests, ok := p.e.(consensus.CertificateRequests)
	return requests, ok
}

// hasCertificate returns true when the TLS directory has a certificate and a key for PostgreSQL
func (p *PostgresKeeper) hasCertificate() bool {
	for _, name := range []string{tlsCertFile, tlsKeyFile, tlsRootFile} {
		if _, err := os.Stat(p.tlsFile(name)); err != nil {
			return false
		}
	}
	return true
}

// waitsForCertificate returns true when PostgreSQL must not start yet: the keeper manages its certificate, doesn't
// have one, and --pg-start-without-tls isn't set
func (p *PostgresKeeper) waitsForCertificate() bool {
	_, managed := p.certificateRequests()
	return managed && !p.cfg.PGStartWithoutTLS && !p.hasCertificate()
}

// tlsParameters returns the ssl parameters of PostgreSQL when the keeper manages its certificate and has one
func (p *PostgresKeeper) tlsParameters() common.Parameters {
	if _, managed := p.certificateRequests(); !managed || !p.hasCertificate() {
		return nil
	}
	return common.Parameters{
		"ssl":           "on",
		"ssl_cert_file": p.tlsFile(tlsCertFile),
		"ssl_key_file":  p.tlsFile(tlsKeyFile),
		"ssl_ca_file":   p.tlsFile(tlsRootFile),
	}
}

// addName adds name to names when a certificate can have it (not empty, not a wildcard, a valid host name or ip
// address) and it isn't in there already
func addName(names []string, name string) []string {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if ip := net.ParseIP(name); ip != nil {
		if ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			return names
		}
		name = ip.String()
	}
	// a name a certificate can't have, like a host name with an underscore, would fail the whole request
	if name == "" || !oriontls.IsValidServer(name) || slices.Contains(names, name) {
		return names
	}
	return append(names, name)
}

// detectNames returns the names PostgreSQL needs on its certificate: the name and the fully qualified name of the
// host, localhost, its ip addresses, the listen and advertise addresses of the keeper, and extra
func (p *PostgresKeeper) detectNames(ctx context.Context, extra []string) []string {
	_, logger := logging.GetLogComponent(ctx, logging.KeeperComponent)
	var names []string
	if host, err := hostname(); err == nil {
		names = addName(names, host)
		lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
		if fqdn, lookupErr := lookupCNAME(lookupCtx, host); lookupErr == nil {
			names = addName(names, fqdn)
		}
		cancel()
	} else {
		logger.Warn().AnErr(logging.KeyErr, err).Msg("failed to get the hostname for the certificate of PostgreSQL")
	}
	names = addName(names, "localhost")
	names = addName(names, "127.0.0.1")
	names = addName(names, "::1")
	if addrs, err := interfaceAddrs(); err == nil {
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				names = addName(names, ipNet.IP.String())
			}
		}
	} else {
		logger.Warn().AnErr(logging.KeyErr, err).Msg("failed to get the ip addresses for the certificate of PostgreSQL")
	}
	names = addName(names, p.pgListenAddress)
	names = addName(names, p.pgAdvertiseAddress)
	for _, name := range extra {
		names = addName(names, name)
	}
	return names
}

// missingNames returns the names that cert doesn't have
func missingNames(cert *x509.Certificate, names []string) []string {
	var missing []string
	for _, name := range names {
		if cert.VerifyHostname(name) != nil {
			missing = append(missing, name)
		}
	}
	return missing
}

// renewReason returns why the keeper needs a new certificate instead of cert at now, for names; "" when it doesn't
func renewReason(cert *x509.Certificate, names []string, now time.Time) string {
	if cert == nil {
		return "no certificate"
	}
	if missing := missingNames(cert, names); len(missing) > 0 {
		return "missing names: " + strings.Join(missing, ", ")
	}
	renewAt := cert.NotBefore.Add(cert.NotAfter.Sub(cert.NotBefore) * renewNumerator / renewDenominator)
	if now.After(renewAt) {
		return "it expires at " + cert.NotAfter.Format(time.RFC3339)
	}
	return ""
}

// parsePEMCertificates returns the certificates in data
func parsePEMCertificates(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return certs, nil
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
	}
}

// currentCertificate returns the certificate PostgreSQL has now; nil when there is none
func (p *PostgresKeeper) currentCertificate() *x509.Certificate {
	data, err := os.ReadFile(p.tlsFile(tlsCertFile))
	if err != nil {
		return nil
	}
	certs, err := parsePEMCertificates(data)
	if err != nil || len(certs) == 0 {
		return nil
	}
	return certs[0]
}

// requestKey returns the private key of the pending certificate request; nil when there is none
func (p *PostgresKeeper) requestKey() crypto.Signer {
	data, err := os.ReadFile(p.tlsFile(tlsRequestKeyFile))
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil
	}
	return signer
}

type publicKey interface{ Equal(crypto.PublicKey) bool }

// sameKey returns true when pub is the public key of key
func sameKey(key crypto.Signer, pub crypto.PublicKey) bool {
	keyPub, ok := key.Public().(publicKey)
	return ok && keyPub.Equal(pub)
}

// checkSignedChain checks the certificate the cli signed for key: the certificate for key, signed by the intermediate
// in chain, which root signed, valid at now. It returns the certificate.
func checkSignedChain(chain, root []byte, key crypto.Signer, now time.Time) (*x509.Certificate, error) {
	certs, err := parsePEMCertificates(chain)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errChain, err)
	}
	roots, err := parsePEMCertificates(root)
	if err != nil {
		return nil, fmt.Errorf("%w: the root: %v", errChain, err)
	}
	if len(certs) != 2 || len(roots) != 1 {
		return nil, fmt.Errorf("%w: expected a certificate, its intermediate and a root", errChain)
	}
	leaf, intermediate := certs[0], certs[1]
	if !sameKey(key, leaf.PublicKey) {
		return nil, fmt.Errorf("%w: it isn't for the key of the request", errChain)
	}
	if err = leaf.CheckSignatureFrom(intermediate); err != nil {
		return nil, fmt.Errorf("%w: %v", errChain, err)
	}
	if err = intermediate.CheckSignatureFrom(roots[0]); err != nil {
		return nil, fmt.Errorf("%w: the intermediate: %v", errChain, err)
	}
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, fmt.Errorf("%w: it is valid from %s to %s only", errChain, leaf.NotBefore.Format(time.RFC3339),
			leaf.NotAfter.Format(time.RFC3339))
	}
	return leaf, nil
}

// installCertificate makes the signed certificate of req the certificate of PostgreSQL, with key: the certificate,
// the root and the key in the TLS directory
func (p *PostgresKeeper) installCertificate(req *cluster.CertificateRequest, key crypto.Signer) error {
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// the certificate first: PostgreSQL only loads them on a reload, which follows
	if err = oriontls.WriteFile(p.tlsFile(tlsCertFile), req.Chain, false); err != nil {
		return err
	}
	if err = oriontls.WriteFile(p.tlsFile(tlsRootFile), req.Root, false); err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err = oriontls.WriteFile(p.tlsFile(tlsKeyFile), keyPEM, true); err != nil {
		return err
	}
	if err = os.Remove(p.tlsFile(tlsRequestKeyFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// newCertificateRequest makes a new key and a certificate request for names, and puts it in the store
func (p *PostgresKeeper) newCertificateRequest(ctx context.Context, requests consensus.CertificateRequests,
	names []string, now time.Time) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	template := &x509.CertificateRequest{Subject: pkix.Name{CommonName: pki.PostgresServerName}}
	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err = oriontls.MkdirPrivate(p.tlsDir()); err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err = oriontls.WriteFile(p.tlsFile(tlsRequestKeyFile), keyPEM, true); err != nil {
		return err
	}
	return requests.PutCertificateRequest(ctx, &cluster.CertificateRequest{
		UID:         p.keeperLocalState.UID,
		Request:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}),
		RequestTime: now,
	})
}

// requestFor returns the names of the certificate request req when it is for key, and false when it isn't
func requestFor(req *cluster.CertificateRequest, key crypto.Signer) ([]string, bool) {
	if key == nil || req == nil {
		return nil, false
	}
	request, sans, err := pki.ParsePostgresRequest(req.Request)
	if err != nil || !sameKey(key, request.PublicKey) {
		return nil, false
	}
	return sans, true
}

// hasAll returns true when sans has all names
func hasAll(sans, names []string) bool {
	for _, name := range names {
		if !slices.Contains(sans, name) {
			return false
		}
	}
	return true
}

// updateCertificate does one step to keep the certificate of PostgreSQL up to date: it installs a signed certificate
// for the pending request, or makes a new request when the certificate misses a name or nears its expiry. It returns
// true when it installed a certificate.
func (p *PostgresKeeper) updateCertificate(ctx context.Context, extraNames []string, now time.Time) (bool, error) {
	_, logger := logging.GetLogComponent(ctx, logging.KeeperComponent)
	requests, managed := p.certificateRequests()
	if !managed {
		return false, nil
	}
	names := p.detectNames(ctx, extraNames)
	reason := renewReason(p.currentCertificate(), names, now)
	if reason == "" {
		return false, nil
	}
	req, _, err := requests.GetCertificateRequest(ctx, p.keeperLocalState.UID)
	if err != nil {
		return false, fmt.Errorf("failed to get the certificate request: %w", err)
	}
	key := p.requestKey()
	if sans, ours := requestFor(req, key); ours {
		switch {
		case req.Pending() && hasAll(sans, names):
			logger.Debug().Str("reason", reason).Msg("the certificate request of PostgreSQL waits for pki sign")
			return false, nil
		case !req.Pending():
			// A signed certificate is installed even when a name came up after the request (e.g. a new proxy): it
			// serves the names it has, and the next step requests one with the missing names. Throwing it away
			// would keep PostgreSQL waiting for another pki sign.
			leaf, chainErr := checkSignedChain(req.Chain, req.Root, key, now)
			if chainErr == nil {
				if err = p.installCertificate(req, key); err != nil {
					return false, fmt.Errorf("failed to install the certificate of PostgreSQL: %w", err)
				}
				logger.Info().Time("notAfter", leaf.NotAfter).Msg("installed the signed certificate of PostgreSQL")
				return true, nil
			}
			logger.Warn().AnErr(logging.KeyErr, chainErr).Msg("refused the certificate of PostgreSQL in the store")
		}
	}
	if err = p.newCertificateRequest(ctx, requests, names, now); err != nil {
		return false, fmt.Errorf("failed to make a certificate request for PostgreSQL: %w", err)
	}
	logger.Info().Str("reason", reason).Strs("names", names).
		Msg("requested a certificate for PostgreSQL: sign it with orion-cli pki sign")
	return false, nil
}

// extraNames returns the names of the certificate of PostgreSQL that the keeper can't detect: the names of the
// cluster spec (pgTLSNames), and the addresses of the proxies, so clients can verify it through a proxy. A proxy
// that is gone keeps its address in the current certificate: a missing name gets a new one, a removed one doesn't.
func (p *PostgresKeeper) extraNames(ctx context.Context) []string {
	_, logger := logging.GetLogComponent(ctx, logging.KeeperComponent)
	var extra []string
	if cd, _, err := p.e.GetClusterData(ctx); err == nil && cd != nil && cd.Cluster != nil {
		extra = append(extra, cd.Cluster.Spec.PGTLSNames...)
	}
	proxies, err := p.e.GetProxiesInfo(ctx)
	if err != nil {
		logger.Warn().AnErr(logging.KeyErr, err).Msg("failed to get the addresses of the proxies for the certificate")
	}
	infos := proxies.ToSlice()
	sort.Sort(infos)
	for _, info := range infos {
		extra = append(extra, info.Addresses...)
	}
	return extra
}

// updateCertificateAndReload runs updateCertificate with the extra names of the cluster spec, and reloads PostgreSQL
// when it runs and got a new certificate
func (p *PostgresKeeper) updateCertificateAndReload(ctx context.Context) {
	_, logger := logging.GetLogComponent(ctx, logging.KeeperComponent)
	if _, managed := p.certificateRequests(); !managed {
		return
	}
	installed, err := p.updateCertificate(ctx, p.extraNames(ctx), time.Now())
	if err != nil {
		logger.Error().AnErr(logging.KeyErr, err).Msg("failed to update the certificate of PostgreSQL")
		return
	}
	if !installed || p.pgm == nil {
		return
	}
	// a renewal keeps the same files and parameters: PostgreSQL only loads the new certificate on a reload
	if started, startedErr := p.pgm.IsStarted(); startedErr == nil && started {
		if err = p.pgm.Reload(ctx); err != nil {
			logger.Error().AnErr(logging.KeyErr, err).Msg("failed to reload PostgreSQL for its new certificate")
		}
	}
}
