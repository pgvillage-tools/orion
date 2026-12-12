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
	"bytes"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/logging"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// The certificates of PostgreSQL (#326): the keepers put their certificate requests in the store; the cli lists
// them here, signs them with the postgres intermediate, and puts the certificates back. The api only checks and
// stores them: it has no CA key.

// errNoCertificateRequests is the detail when the store doesn't hold certificate requests (the kubernetes backend)
const errNoCertificateRequests = "this store doesn't hold certificate requests"

// errCertificate is a signed certificate the api refuses
var errCertificate = errors.New("invalid certificate")

// CertificateRequestsRoutes returns the routes of the certificate requests of the keepers
func (h *Handlers) CertificateRequestsRoutes() []Route {
	return []Route{
		{endpoints.CertificateRequestsEndPoint.Route(endpoints.MethodGet), h.CertificateRequestsHandler},
		{endpoints.CertificateRequestEndPoint.Route(endpoints.MethodPut), h.SignedCertificateHandler},
	}
}

// CertificateRequestsHandler returns the certificate requests of the keepers, sorted on uid; none with a store that
// doesn't hold them
func (h *Handlers) CertificateRequestsHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := storeContext(r.Context(), h.storeTimeout)
	defer cancel()
	requests := apiv1.CertificateRequests{}
	if store, ok := h.client.(consensus.CertificateRequests); ok {
		found, err := store.GetCertificateRequests(ctx)
		if err != nil {
			handleError(ctx, err, w, "failed to get the certificate requests")
			return
		}
		if found != nil {
			requests = found
		}
	}
	h.writeJSON(ctx, w, requests)
}

// checkSignedCertificate checks the certificate the cli signed for request: it is a server certificate of PostgreSQL
// for the key of the request, signed by the intermediate in the chain, which the root signed. With claim, the root
// must have that fingerprint (the root of the PKI of this cluster). It returns the certificate.
func checkSignedCertificate(request []byte, signed endpoints.SignedCertificate, claim string, now time.Time) (
	*x509.Certificate, error) {
	csr, _, err := pki.ParsePostgresRequest(request)
	if err != nil {
		return nil, fmt.Errorf("%w: the request in the store: %v", errCertificate, err)
	}
	root, err := parseOne(signed.Root, "root")
	if err != nil {
		return nil, err
	}
	if claim != "" && rootFingerprint(root) != claim {
		return nil, fmt.Errorf("%w: the root %s isn't the root of the PKI of this cluster (%s)", errCertificate,
			rootFingerprint(root), claim)
	}
	certs, err := parseCertificates(signed.Chain)
	if err != nil {
		return nil, err
	}
	if len(certs) != 2 {
		return nil, fmt.Errorf("%w: expected the certificate and its intermediate, got %d certificates",
			errCertificate, len(certs))
	}
	leaf, intermediate := certs[0], certs[1]
	if !intermediate.IsCA || intermediate.Subject.CommonName != pki.PostgresIntermediate ||
		intermediate.CheckSignatureFrom(root) != nil {
		return nil, fmt.Errorf("%w: the intermediate isn't the %s intermediate signed by the root", errCertificate,
			pki.PostgresIntermediate)
	}
	if err = leaf.CheckSignatureFrom(intermediate); err != nil {
		return nil, fmt.Errorf("%w: %v", errCertificate, err)
	}
	type publicKey interface{ Equal(crypto.PublicKey) bool }
	if pub, ok := csr.PublicKey.(publicKey); !ok || !pub.Equal(leaf.PublicKey) {
		return nil, fmt.Errorf("%w: it isn't for the key of the certificate request", errCertificate)
	}
	if leaf.Subject.CommonName != pki.PostgresServerName ||
		!slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		return nil, fmt.Errorf("%w: it isn't a server certificate for %s", errCertificate, pki.PostgresServerName)
	}
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
		return nil, fmt.Errorf("%w: it is valid from %s to %s only", errCertificate,
			leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339))
	}
	return leaf, nil
}

// pkiClaim returns the fingerprint of the root that has the claim on the PKI; "" without a claim, or when the store
// doesn't hold one
func (h *Handlers) pkiClaim(r *http.Request) (string, error) {
	claimer, ok := h.client.(consensus.PKIClaimer)
	if !ok {
		return "", nil
	}
	ctx, cancel := storeContext(r.Context(), h.storeTimeout)
	defer cancel()
	return claimer.PKIClaim(ctx)
}

// SignedCertificateHandler stores the certificate the cli signed for the request of a keeper, when the request is
// still the one the cli signed
func (h *Handlers) SignedCertificateHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, logger := logging.GetLogComponent(ctx, logging.WebApiComponent)
	if !onlyCLI(w, r) {
		return
	}
	store, ok := h.client.(consensus.CertificateRequests)
	if !ok {
		endpoints.WriteProblem(w, http.StatusNotImplemented, errNoCertificateRequests)
		return
	}
	var signed endpoints.SignedCertificate
	if err := decodeBody(r, &signed); err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	uid := r.PathValue("uid")
	storeCtx, cancel := storeContext(ctx, h.storeTimeout)
	defer cancel()
	req, pair, err := store.GetCertificateRequest(storeCtx, uid)
	if err != nil {
		handleError(ctx, err, w, "failed to get the certificate request")
		return
	}
	if req == nil {
		endpoints.WriteProblem(w, http.StatusNotFound, "keeper "+uid+" has no certificate request")
		return
	}
	if !bytes.Equal(req.Request, signed.Request) {
		endpoints.WriteProblem(w, http.StatusConflict, "keeper "+uid+" made a new certificate request: sign that one")
		return
	}
	claim, err := h.pkiClaim(r)
	if err != nil {
		handleError(ctx, err, w, "failed to get the claim on the PKI")
		return
	}
	leaf, err := checkSignedCertificate(req.Request, signed, claim, time.Now())
	if err != nil {
		endpoints.WriteProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Chain, req.Root, req.SignTime = signed.Chain, signed.Root, time.Now()
	err = store.AtomicPutCertificateRequest(storeCtx, req, pair)
	if errors.Is(err, consensus.ErrKeyModified) {
		endpoints.WriteProblem(w, http.StatusConflict, "keeper "+uid+" made a new certificate request: sign that one")
		return
	}
	if err != nil {
		handleError(ctx, err, w, "failed to store the certificate")
		return
	}
	logger.Info().Str("keeper", uid).Strs("names", append(leaf.DNSNames, ipStrings(leaf)...)).
		Time("notAfter", leaf.NotAfter).Msg("stored the certificate of a keeper")
	h.writeJSON(ctx, w, req)
}

// ipStrings returns the IP addresses of cert as strings
func ipStrings(cert *x509.Certificate) []string {
	ips := make([]string, 0, len(cert.IPAddresses))
	for _, ip := range cert.IPAddresses {
		ips = append(ips, ip.String())
	}
	return ips
}
