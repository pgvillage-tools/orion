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
	"slices"
	"strings"
	"time"

	cluster "github.com/pgvillage-tools/orion/api/v1"
)

// apisInfoDir is the directory of the apis of a cluster, below the path of the cluster
const apisInfoDir = "apis"

// APIRegistry holds the apis of a cluster, so the cli can reach every one of them (#327). It is optional: the
// kubernetes store doesn't implement it.
type APIRegistry interface {
	// SetAPIInfo publishes info of an api, under its uid, for ttl: an api that stops publishing drops out
	SetAPIInfo(ctx context.Context, info *cluster.APIInfo, ttl time.Duration) error
	// GetAPIsInfo returns the apis that published within their ttl, sorted on uid
	GetAPIsInfo(ctx context.Context) (cluster.APIsInfo, error)
}

var _ APIRegistry = (*KVBackedStore)(nil)

// SetAPIInfo implements APIRegistry
func (s *KVBackedStore) SetAPIInfo(ctx context.Context, info *cluster.APIInfo, ttl time.Duration) error {
	return s.putInfo(ctx, apisInfoDir, info.UID, info, ttl)
}

// GetAPIsInfo implements APIRegistry
func (s *KVBackedStore) GetAPIsInfo(ctx context.Context) (cluster.APIsInfo, error) {
	infos, err := listInfos[cluster.APIInfo](ctx, s, apisInfoDir)
	if err != nil {
		return nil, err
	}
	apis := cluster.APIsInfo(infos)
	slices.SortFunc(apis, func(a, b *cluster.APIInfo) int { return strings.Compare(a.UID, b.UID) })
	return apis, nil
}
