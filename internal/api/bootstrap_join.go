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

package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/pgvillage-tools/orion/internal/logging"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	"github.com/pgvillage-tools/orion/pkg/bootstrap"
	oriontls "github.com/pgvillage-tools/orion/pkg/tls"
)

// The join (#327): an api in bootstrap mode joins the PKI that another api claimed, instead of making a CA of its own.
// After the proofs, it makes its key and a certificate request; the cli signs it, and the api checks the certificate
// and the root (the claimed one) and switches to normal mode. See docs/api/bootstrap-design.md, "Several apis".

// errJoinNoClaim is the detail of a join while no api has the PKI
const errJoinNoClaim = "there is no PKI to join: no api bootstrapped this cluster yet; bootstrap the first api " +
	"with `orion-cli bootstrap`"

// checkClaimed returns the fingerprint of the root that has the claim; an error when there is none. Without a claimer
// (the kubernetes backend) it returns "": the root isn't checked against a claim then. The caller holds the mutex.
func (b *bootstrapper) checkClaimed(ctx context.Context) (string, *bootstrapError) {
	if b.claimer == nil {
		return "", nil
	}
	ctx, cancel := storeContext(ctx, b.storeTimeout)
	defer cancel()
	claim, err := b.claimer.PKIClaim(ctx)
	if err != nil {
		return "", claimError(err)
	}
	if claim == "" {
		return "", &bootstrapError{status: http.StatusConflict, detail: errJoinNoClaim}
	}
	return claim, nil
}

// certificateRequest returns a certificate request of the api for key, with names (DNS names and IP addresses)
func certificateRequest(key crypto.Signer, names []string) ([]byte, error) {
	template := &x509.CertificateRequest{Subject: pkix.Name{CommonName: pki.APIServerName}}
	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			if !slices.ContainsFunc(template.IPAddresses, ip.Equal) {
				template.IPAddresses = append(template.IPAddresses, ip)
			}
		} else if name != "" && !slices.Contains(template.DNSNames, name) {
			template.DNSNames = append(template.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

// joinRequest makes the key of the api and returns its certificate request, with the detected names and sans, on the
// proven TLS connection with keying material ekm
func (b *bootstrapper) joinRequest(ctx context.Context, ekm []byte, sans []string,
	algorithm oriontls.KeyAlgorithm) ([]byte, *bootstrapError) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	now := b.now()
	b.prune(now)
	if err := b.check(now); err != nil {
		return nil, err
	}
	session, bErr := b.provenSession(ekm)
	if bErr != nil {
		return nil, bErr
	}
	if _, bErr = b.checkClaimed(ctx); bErr != nil {
		return nil, bErr
	}
	if algorithm == "" {
		algorithm = oriontls.DefaultKeyAlgorithm
	}
	if !slices.Contains(oriontls.KeyAlgorithms(), algorithm) {
		return nil, &bootstrapError{status: http.StatusBadRequest,
			detail: fmt.Sprintf("unknown key algorithm %q", algorithm)}
	}
	key := oriontls.PrivateKey{Algorithm: algorithm}
	if err := key.Generate(); err != nil {
		return nil, &bootstrapError{status: http.StatusInternalServerError,
			detail: "failed to create a private key: " + err.Error()}
	}
	request, err := certificateRequest(key.Signer(), append(append([]string{}, b.sans...), sans...))
	if err != nil {
		return nil, &bootstrapError{status: http.StatusInternalServerError,
			detail: "failed to create the certificate request: " + err.Error()}
	}
	// a new key every time: only the last request of this connection can be signed
	session.joinKey = key.Signer()
	return request, nil
}

// checkJoin checks what the cli sent for the join: the certificate is for key, a server certificate of the api, valid
// at now, signed by the intermediate in the chain, which is signed by the root; the root has fingerprint claim (when
// set); the client CA holds CA certificates signed by the root. It returns the certificate.
func checkJoin(req endpoints.BootstrapJoin, key crypto.Signer, claim string, now time.Time) (*x509.Certificate,
	error) {
	root, err := parseOne(req.Root, "root")
	if err != nil {
		return nil, err
	}
	if claim != "" && rootFingerprint(root) != claim {
		return nil, fmt.Errorf("%w: the root %s isn't the root of the PKI of this cluster (%s)", errRenewal,
			rootFingerprint(root), claim)
	}
	if !root.IsCA || root.CheckSignatureFrom(root) != nil {
		return nil, fmt.Errorf("%w: the root isn't a self-signed CA certificate", errRenewal)
	}
	certs, err := parseCertificates(req.Chain)
	if err != nil {
		return nil, err
	}
	if len(certs) != 2 {
		return nil, fmt.Errorf("%w: expected the certificate and its intermediate, got %d certificates", errRenewal,
			len(certs))
	}
	leaf, intermediate := certs[0], certs[1]
	if !intermediate.IsCA || intermediate.CheckSignatureFrom(root) != nil {
		return nil, fmt.Errorf("%w: the intermediate isn't a CA signed by the root", errRenewal)
	}
	if err = leaf.CheckSignatureFrom(intermediate); err != nil {
		return nil, fmt.Errorf("%w: %v", errRenewal, err)
	}
	type publicKey interface{ Equal(crypto.PublicKey) bool }
	if pub, ok := key.Public().(publicKey); !ok || !pub.Equal(leaf.PublicKey) {
		return nil, fmt.Errorf("%w: it isn't for the key of the certificate request", errRenewal)
	}
	if leaf.Subject.CommonName != pki.APIServerName || !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		return nil, fmt.Errorf("%w: it isn't a server certificate for %s", errRenewal, pki.APIServerName)
	}
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
		return nil, fmt.Errorf("%w: it is valid from %s to %s only", errRenewal, leaf.NotBefore.Format(time.RFC3339),
			leaf.NotAfter.Format(time.RFC3339))
	}
	clientCAs, err := parseCertificates(req.ClientCA)
	if err != nil {
		return nil, err
	}
	if len(clientCAs) == 0 {
		return nil, fmt.Errorf("%w: there is no client CA", errRenewal)
	}
	for _, ca := range clientCAs {
		if !ca.IsCA || ca.CheckSignatureFrom(root) != nil {
			return nil, fmt.Errorf("%w: the client CA %s isn't a CA signed by the root", errRenewal,
				ca.Subject.CommonName)
		}
	}
	return leaf, nil
}

// join checks and stores the certificate of the api from the cli, on the proven TLS connection with keying material
// ekm that asked for the certificate request: the secret is used up then
func (b *bootstrapper) join(ctx context.Context, ekm []byte, req endpoints.BootstrapJoin) (*x509.Certificate,
	*bootstrapError) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	now := b.now()
	b.prune(now)
	if err := b.check(now); err != nil {
		return nil, err
	}
	session, bErr := b.provenSession(ekm)
	if bErr != nil {
		return nil, bErr
	}
	if session.joinKey == nil {
		return nil, &bootstrapError{status: http.StatusConflict, detail: "no certificate request on this " +
			"connection: post to " + string(endpoints.BootstrapJoinRequestEndPoint) + " first"}
	}
	claim, bErr := b.checkClaimed(ctx)
	if bErr != nil {
		return nil, bErr
	}
	leaf, err := checkJoin(req, session.joinKey, claim, now)
	if err != nil {
		return nil, &bootstrapError{status: http.StatusBadRequest, detail: err.Error()}
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(session.joinKey)
	if err == nil {
		keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
		err = pki.WriteJoinedAPIFiles(b.dir, req.Chain, keyPEM, req.ClientCA)
	}
	if err == nil {
		// the secret is used up; there is no archive to delete, the confirmation still checks the client certificate
		err = writeBootstrapState(b.dir, bootstrapState{State: stateHandedOver})
	}
	if err != nil {
		return nil, &bootstrapError{status: http.StatusInternalServerError,
			detail: "failed to store the certificate of the api: " + err.Error()}
	}
	b.usedUp = true
	clear(b.sessions)
	return leaf, nil
}

// BootstrapJoinRequestHandler makes the key of the api and returns its certificate request, on a proven TLS
// connection, when another api has the PKI of the cluster
func (h *Handlers) BootstrapJoinRequestHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, logger := logging.GetLogComponent(ctx, logging.WebApiComponent)
	ekm, err := bootstrap.ExportKeyingMaterial(r.TLS)
	if err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	var req endpoints.BootstrapJoinRequestRequest
	if err = decodeBody(r, &req); err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	request, bErr := h.bootstrap.joinRequest(ctx, ekm, req.SANs, oriontls.KeyAlgorithm(req.KeyAlgorithm))
	if bErr != nil {
		logger.Warn().Str("client", r.RemoteAddr).Str("reason", bErr.detail).Msg("refused a join request")
		writeBootstrapError(w, bErr)
		return
	}
	logger.Info().Str("client", r.RemoteAddr).Msg("created a key and a certificate request to join the PKI")
	h.writeJSON(ctx, w, endpoints.BootstrapJoinRequestResponse{Request: request})
}

// BootstrapJoinHandler takes the signed certificate, the root and the client CA, stores them, and switches the api to
// normal mode
func (h *Handlers) BootstrapJoinHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, logger := logging.GetLogComponent(ctx, logging.WebApiComponent)
	ekm, err := bootstrap.ExportKeyingMaterial(r.TLS)
	if err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	var req endpoints.BootstrapJoin
	if err = decodeBody(r, &req); err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	leaf, bErr := h.bootstrap.join(ctx, ekm, req)
	if bErr != nil {
		logger.Warn().Str("client", r.RemoteAddr).Str("reason", bErr.detail).Msg("refused a join")
		writeBootstrapError(w, bErr)
		return
	}
	logger.Info().Str("client", r.RemoteAddr).Time("notAfter", leaf.NotAfter).
		Msg("joined the PKI of the cluster: the secret is used up, switching to normal mode")
	h.writeJSON(ctx, w, endpoints.BootstrapStatusResponse{Status: endpoints.BootstrapStatusJoined})
	h.finishBootstrap()
}
