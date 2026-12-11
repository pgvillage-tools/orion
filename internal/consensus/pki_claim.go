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
	"errors"
	"path/filepath"
)

// pkiClaimKey is the key of the claim on the PKI, below the path of the cluster
const pkiClaimKey = "pki/root"

// PKIClaimer holds the claim on the PKI of the cluster: the SHA-256 fingerprint of the root of the first api that
// bootstrapped. Other apis join that PKI instead of making a CA of their own (docs/api/bootstrap-design.md).
type PKIClaimer interface {
	// ClaimPKI claims the PKI for the root with fingerprint fp, unless another root has the claim. It returns the
	// fingerprint that has the claim: fp when it got the claim or had it already.
	ClaimPKI(ctx context.Context, fp string) (string, error)
	// PKIClaim returns the fingerprint of the root that has the claim, "" when there is none
	PKIClaim(ctx context.Context) (string, error)
	// ReleasePKIClaim removes the claim, only when the root with fingerprint fp has it
	ReleasePKIClaim(ctx context.Context, fp string) error
}

var _ PKIClaimer = (*KVBackedStore)(nil)

func (s *KVBackedStore) pkiClaimPath() string {
	return filepath.Join(s.clusterPath, pkiClaimKey)
}

// ClaimPKI implements PKIClaimer: it creates the key only when it doesn't exist (an atomic create)
func (s *KVBackedStore) ClaimPKI(ctx context.Context, fp string) (string, error) {
	_, err := s.store.AtomicPut(ctx, s.pkiClaimPath(), []byte(fp), nil, nil)
	if err == nil {
		return fp, nil
	}
	if !errors.Is(err, ErrKeyModified) {
		return "", err
	}
	// the key exists: it may be ours already (a retry)
	return s.PKIClaim(ctx)
}

// PKIClaim implements PKIClaimer
func (s *KVBackedStore) PKIClaim(ctx context.Context) (string, error) {
	pair, err := s.store.Get(ctx, s.pkiClaimPath())
	if errors.Is(err, ErrKeyNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(pair.Value), nil
}

// ReleasePKIClaim implements PKIClaimer
func (s *KVBackedStore) ReleasePKIClaim(ctx context.Context, fp string) error {
	claim, err := s.PKIClaim(ctx)
	if err != nil || claim != fp {
		return err
	}
	return s.store.Delete(ctx, s.pkiClaimPath())
}
