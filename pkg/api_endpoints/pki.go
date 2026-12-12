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

package api_endpoints

import "time"

// The endpoints of the online renewal of the api certificate (see docs/api/certificates.md). Only the cli (the client
// certificate with CommonName orion-cli) can use them. The private key of the api stays on the api.
const (
	// APICertificateRequestEndPoint makes the api create a new private key, which it keeps in memory, and return a
	// certificate request for it (POST, APICertificateRequestRequest, returns APICertificateRequestResponse). A new
	// request replaces the one before.
	APICertificateRequestEndPoint EndPoint = "pki/api/csr"
	// APICertificateEndPoint takes the signed certificate for the last request (PUT, APICertificate, returns
	// APICertificateResponse): the api stores it with the new key, and serves new connections with it
	APICertificateEndPoint EndPoint = "pki/api/certificate"
	// APIClientCAEndPoint takes a new api client intermediate (PUT, APIClientCA, returns APIClientCAResponse): the
	// api accepts client certificates signed by it from then on, and by the intermediates it had, while they are
	// valid
	APIClientCAEndPoint EndPoint = "pki/api/client-ca"
)

// APICertificateRequestRequest is sent to the APICertificateRequestEndPoint
type APICertificateRequestRequest struct {
	// KeyAlgorithm is the algorithm of the new private key (e.g. ecdsa-p256); that of the current key when empty
	KeyAlgorithm string `json:"keyAlgorithm,omitempty"`
}

// APICertificateRequestResponse is returned by the APICertificateRequestEndPoint
type APICertificateRequestResponse struct {
	// Request is the PEM encoded certificate request (base64 in JSON)
	Request []byte `json:"request"`
}

// APICertificate is sent to the APICertificateEndPoint
type APICertificate struct {
	// Chain is the new certificate followed by the server intermediate that signed it, PEM encoded (base64 in JSON)
	Chain []byte `json:"chain"`
	// Root is the root of the CA, PEM encoded: only with a new server intermediate (an online renewal of the
	// intermediate). The api trusts the new intermediate when the root signed it and the intermediate the api has.
	Root []byte `json:"root,omitempty"`
}

// APICertificateResponse is returned by the APICertificateEndPoint
type APICertificateResponse struct {
	// Serial is the serial number of the certificate the api serves with now (hex)
	Serial string `json:"serial"`
	// NotAfter is its expiry
	NotAfter time.Time `json:"notAfter"`
}

// APIClientCA is sent to the APIClientCAEndPoint
type APIClientCA struct {
	// Intermediate is the new api client intermediate, PEM encoded (base64 in JSON)
	Intermediate []byte `json:"intermediate"`
	// Root is the root of the CA, PEM encoded: the api trusts the new intermediate when the root signed it and an
	// api client intermediate the api has
	Root []byte `json:"root"`
}

// APIClientCAResponse is returned by the APIClientCAEndPoint
type APIClientCAResponse struct {
	// Intermediates are the api client intermediates the api accepts client certificates of now, the new one first
	Intermediates []APIClientCAIntermediate `json:"intermediates"`
}

// APIClientCAIntermediate is an api client intermediate the api accepts client certificates of
type APIClientCAIntermediate struct {
	// Serial is its serial number (hex)
	Serial string `json:"serial"`
	// NotAfter is its expiry
	NotAfter time.Time `json:"notAfter"`
}

// The endpoints of the certificates of PostgreSQL (#326): the keepers put their certificate requests in the store,
// the cli signs them with the postgres intermediate. Only the cli can sign.
const (
	// CertificateRequestsEndPoint lists the certificate requests of the keepers, pending and signed (GET, returns
	// apiv1.CertificateRequests)
	CertificateRequestsEndPoint EndPoint = "pki/certificates"
	// CertificateRequestEndPoint takes the signed certificate for the request of a keeper (PUT, SignedCertificate,
	// returns the apiv1.CertificateRequest)
	CertificateRequestEndPoint EndPoint = "pki/certificates/{uid}"
)

// SignedCertificate is sent to the CertificateRequestEndPoint
type SignedCertificate struct {
	// Request is the certificate request the cli signed, PEM encoded (base64 in JSON): the api refuses the
	// certificate when the keeper made a new request in the meantime
	Request []byte `json:"request"`
	// Chain is the certificate followed by the postgres intermediate, PEM encoded (base64 in JSON)
	Chain []byte `json:"chain"`
	// Root is the root of the PKI, PEM encoded (base64 in JSON)
	Root []byte `json:"root"`
}
