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

package consensus

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	cluster "github.com/pgvillage-tools/orion/api/v1"
)

// certificateRequestsDir is the directory of the certificate requests of the keepers, below the path of the cluster
const certificateRequestsDir = "certificates"

// CertificateRequests holds the certificate requests of the keepers and the certificates the cli signed for them
// (#326). They have no ttl: a keeper keeps its signed certificate. It is optional: the kubernetes store doesn't
// implement it.
type CertificateRequests interface {
	// PutCertificateRequest stores req under its uid, replacing what was there
	PutCertificateRequest(ctx context.Context, req *cluster.CertificateRequest) error
	// GetCertificateRequest returns the request of the keeper uid with its pair (for AtomicPutCertificateRequest);
	// nil when there is none
	GetCertificateRequest(ctx context.Context, uid string) (*cluster.CertificateRequest, *KVPair, error)
	// GetCertificateRequests returns all requests, sorted on uid
	GetCertificateRequests(ctx context.Context) (cluster.CertificateRequests, error)
	// AtomicPutCertificateRequest stores req only when its key is still at previous; ErrKeyModified otherwise
	AtomicPutCertificateRequest(ctx context.Context, req *cluster.CertificateRequest, previous *KVPair) error
}

var _ CertificateRequests = (*KVBackedStore)(nil)

func (s *KVBackedStore) certificateRequestPath(uid string) string {
	return filepath.Join(s.clusterPath, certificateRequestsDir, uid)
}

// PutCertificateRequest implements CertificateRequests
func (s *KVBackedStore) PutCertificateRequest(ctx context.Context, req *cluster.CertificateRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return s.store.Put(ctx, s.certificateRequestPath(req.UID), data, nil)
}

// GetCertificateRequest implements CertificateRequests
func (s *KVBackedStore) GetCertificateRequest(ctx context.Context, uid string) (*cluster.CertificateRequest, *KVPair,
	error) {
	pair, err := s.store.Get(ctx, s.certificateRequestPath(uid))
	if errors.Is(err, ErrKeyNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var req cluster.CertificateRequest
	if err = json.Unmarshal(pair.Value, &req); err != nil {
		return nil, nil, err
	}
	return &req, pair, nil
}

// GetCertificateRequests implements CertificateRequests
func (s *KVBackedStore) GetCertificateRequests(ctx context.Context) (cluster.CertificateRequests, error) {
	requests, err := listInfos[cluster.CertificateRequest](ctx, s, certificateRequestsDir)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(requests, func(a, b *cluster.CertificateRequest) int { return strings.Compare(a.UID, b.UID) })
	return requests, nil
}

// AtomicPutCertificateRequest implements CertificateRequests
func (s *KVBackedStore) AtomicPutCertificateRequest(ctx context.Context, req *cluster.CertificateRequest,
	previous *KVPair) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	_, err = s.store.AtomicPut(ctx, s.certificateRequestPath(req.UID), data, previous, nil)
	return err
}
