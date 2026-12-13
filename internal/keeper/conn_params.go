// Copyright 2026 PgVillage
// Copyright 2015 Sorint.lab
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
	cluster "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/common"
	pg "github.com/pgvillage-tools/orion/internal/postgresql"
)

const (
	sslModePrefer     = "prefer"
	sslModeVerifyCA   = "verify-ca"
	sslModeVerifyFull = "verify-full"
)

// socketDir is the directory of the unix socket of PostgreSQL (--pg-socket-dir)
func (p *PostgresKeeper) socketDir() string {
	if p.pgSocketDir == "" {
		return common.PgUnixSocketDirectories
	}
	return p.pgSocketDir
}

// withReplSSL returns cp with the sslmode of the connections to the primary (--pg-repl-ssl-mode). Without one, a
// keeper that has its certificate from Orion verifies the primary (verify-full) with the root of Orion, else prefer.
// With verify-ca or verify-full, such a keeper verifies with the root of Orion too, instead of the default of libpq.
func (p *PostgresKeeper) withReplSSL(cp pg.ConnParams) pg.ConnParams {
	_, managed := p.certificateRequests()
	ownRoot := managed && p.hasCertificate()
	mode := p.pgReplSslMode
	if mode == "" {
		mode = sslModePrefer
		if ownRoot {
			mode = sslModeVerifyFull
		}
	}
	cp = cp.WithSSLMode(mode)
	if ownRoot && (mode == sslModeVerifyCA || mode == sslModeVerifyFull) {
		cp = cp.WithSSLRootCert(p.tlsFile(tlsRootFile))
	}
	return cp
}

func (p *PostgresKeeper) getSUConnParams(db, followedDB *cluster.DB) pg.ConnParams {
	cp := pg.ConnParams{}.
		WithUser(p.pgSUUsername).
		WithHost(followedDB.Status.ListenAddress).
		WithSPort(followedDB.Status.Port).
		WithAppName(common.OrionName(db.UID)).
		WithDbName(defaultDatabase)
	// Only pg_rewind uses the superuser over a remote connection (the replication user might not be enough): it
	// uses the sslmode of replication (--pg-repl-ssl-mode), like the connection of a standby to its primary.
	cp = p.withReplSSL(cp)

	if usesPassword(p.pgSUAuthMethod) {
		cp = cp.WithPassword(p.pgSUPassword)
	}
	return cp
}

func (p *PostgresKeeper) getReplConnParams(db, followedDB *cluster.DB) pg.ConnParams {
	cp := pg.ConnParams{}.
		WithUser(p.pgReplUsername).
		WithHost(followedDB.Status.ListenAddress).
		WithSPort(followedDB.Status.Port).
		WithAppName(common.OrionName(db.UID))
	cp = p.withReplSSL(cp)
	if usesPassword(p.pgReplAuthMethod) {
		cp = cp.WithPassword(p.pgReplPassword)
	}
	return cp
}

func (p *PostgresKeeper) getLocalConnParams() pg.ConnParams {
	cp := pg.ConnParams{}.
		WithUser(p.pgSUUsername).
		WithHost(p.socketDir()).
		WithSPort(p.pgPort).
		WithDbName(defaultDatabase)
		// no sslmode defined since it's not needed and supported over unix sockets
	if usesPassword(p.pgSUAuthMethod) {
		cp = cp.WithPassword(p.pgSUPassword)
	}
	return cp
}

func (p *PostgresKeeper) getLocalReplConnParams() pg.ConnParams {
	cp := pg.ConnParams{}.
		WithUser(p.pgReplUsername).
		WithHost(p.socketDir()).
		WithSPort(p.pgPort)
		// no sslmode defined since it's not needed and supported over unix sockets

	if usesPassword(p.pgReplAuthMethod) {
		cp = cp.WithPassword(p.pgReplPassword)
	}
	return cp
}
