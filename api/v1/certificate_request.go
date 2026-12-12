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

package v1

import "time"

// CertificateRequest is what a keeper puts in the store to get a server certificate for PostgreSQL, and the
// certificate the cli signed for it (#326). The keeper keeps its private key; the cli signs with the postgres
// intermediate, through the api.
type CertificateRequest struct {
	// UID is the uid of the keeper
	UID string `json:"uid"`
	// Request is the certificate request, PEM encoded (base64 in JSON), with the names the keeper needs
	Request []byte `json:"request"`
	// RequestTime is when the keeper made the request
	RequestTime time.Time `json:"requestTime"`
	// Chain is the signed certificate followed by the intermediate that signed it, PEM encoded (base64 in JSON);
	// empty while the request is pending
	Chain []byte `json:"chain,omitempty"`
	// Root is the root of the PKI, PEM encoded (base64 in JSON): what clients verify the certificate with
	Root []byte `json:"root,omitempty"`
	// SignTime is when the cli signed the request
	SignTime time.Time `json:"signTime,omitzero"`
}

// Pending returns true when the request isn't signed yet
func (r *CertificateRequest) Pending() bool {
	return len(r.Request) > 0 && len(r.Chain) == 0
}

// CertificateRequests are the certificate requests of a cluster, sorted on uid
type CertificateRequests []*CertificateRequest
