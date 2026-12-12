---
title: PostgreSQL TLS
summary: TLS between clients and PostgreSQL through the proxy, and between the instances for replication
authors:
  - Sebas Mannem
date: 2026-11-29
---

# PostgreSQL TLS

PostgreSQL itself does the TLS of a cluster that Orion manages, as described in the
[PostgreSQL documentation](https://www.postgresql.org/docs/current/ssl-tcp.html). This page is about the connections
to PostgreSQL. For the certificates of the api and the cli, see [Certificates](../api/certificates.md); for the
store, see [The store](../deploy/store.md#tls-and-client-certificates).

!!! note
    This is the manual way, for now. Orion will issue the certificates of PostgreSQL from its own CA, set the parameters
    and renew the certificates itself ([#326](https://github.com/pgvillage-tools/orion/issues/326)). The signing side
    is there: see [Certificates from Orion](#certificates-from-orion).

## Turn it on

Put the certificate files on every host that runs a keeper, at the same path, and set the parameters in the cluster
spec (see [PostgreSQL parameters](postgres-parameters.md)):

```bash
orion-cli update --patch '{"pgParameters": {
  "ssl": "on",
  "ssl_cert_file": "/etc/orion/pg-tls/server.crt",
  "ssl_key_file": "/etc/orion/pg-tls/server.key",
  "ssl_ca_file": "/etc/orion/pg-tls/ca.crt"
}}'
```

- Every instance gets the same parameters, so any instance can become the primary. The certificate is usually the same
  on every host too (see [Which names the certificate needs](#which-names-the-certificate-needs)).
- Keep the files outside the data directory: the keeper creates it with `initdb` or as a copy of the primary (see
  [Standby resync](resync.md)), so the files can't be there before the instance starts.
- The key file must belong to the user that runs PostgreSQL, with mode `0600` (or `0640` with group root).
- Changing `ssl` and the files only needs a reload, which the keeper does. To renew the certificate, replace the files
  on every host, then reload: change a parameter, or run `SELECT pg_reload_conf()` on each instance.

## Which names the certificate needs

The proxy forwards the TCP connection as it is, so the TLS handshake happens between the client and PostgreSQL. With
`sslmode=verify-full`, the client checks that the certificate has the name it connects to. That is the address of the
proxies, not of the instances: the name of the load balancer or the virtual IP in front of them, or the Kubernetes
Service (see [Deployment layouts](../deploy/layouts.md)).

Replication connects to the instances directly. If replication should verify the names too, the certificate also needs
the listen address of each keeper (`--pg-listen-address`), or give each host its own certificate with both.

## Require TLS

The keeper writes `pg_hba.conf` (see [Custom pg_hba entries](pg-hba.md)). To refuse connections without TLS:

- use `hostssl` in your own entries in `pgHBA`, e.g. `hostssl all all 0.0.0.0/0 scram-sha-256`;
- start the keepers with `--pg-repl-connection-type hostssl` and `--pg-su-connection-type hostssl`, for the entries
  of replication and of `pg_rewind`.

## Between the instances

Standbys connect to the primary, for replication (`primary_conninfo` and `pg_basebackup`) and for `pg_rewind`, with the
sslmode in `--pg-repl-ssl-mode` of the keeper. The default is `prefer`: they use TLS when the primary has it turned
on, and don't verify the certificate. With `verify-ca` or `verify-full`, put the CA in `~/.postgresql/root.crt` of the
user that runs the keeper (`postgres`), or set `PGSSLROOTCERT` in its environment.

## Certificates from Orion

!!! note
    The keepers don't make certificate requests yet: that comes next in
    [#326](https://github.com/pgvillage-tools/orion/issues/326). This section describes the signing side, which is
    there already.

Every keeper makes its own private key, which never leaves its host, and puts a certificate request in the store, with
the names it needs. The cli signs the pending requests with the `postgres` intermediate, and gives the certificates
back through the api, which stores them for the keepers:

```bash
orion-cli pki sign --dry-run
# Keeper keeper1 requested a certificate at 2026-12-12T10:00:00Z for: db1, db1.example.com, 10.0.0.11, localhost, 127.0.0.1

orion-cli pki sign
# Keeper keeper1 requested a certificate at 2026-12-12T10:00:00Z for: db1, db1.example.com, 10.0.0.11, localhost, 127.0.0.1
# Passphrase for the CA keys:
# Created the intermediate postgres in /home/me/.orion/cli/ca/postgres
# Signed the certificate of keeper keeper1: valid until 2027-12-12T10:05:00Z (serial 4d2e…)
```

- **A separate intermediate.** The `postgres` intermediate only signs certificates of PostgreSQL (common name
  `orion-postgres`), so a certificate of a keeper never passes as the api. `pki sign` creates it, signed by the root,
  the first time it signs (`--intermediate-validity`, default `3y`). Clients verify PostgreSQL with the root
  (`~/.orion/cli/ca.crt`).
- **The names come from the request.** Check them with `--dry-run`: it lists the pending requests without signing
  them. A request for another common name, or without names, isn't signed.
- **`--leaf-validity`** (default `1y`) sets the validity of the certificates.
- **Without anyone at a terminal**, e.g. from a timer on the host with the CA keys, give the passphrase with
  `--ca-passphrase-file` or `ORIONCLI_CA_PASSPHRASE`. Then a keeper gets its certificate shortly after it asks for
  one. That keeps the CA keys online on that host: protect it like the CA directory itself.
- **When a keeper makes a new request while the cli signs**, the api refuses the certificate for the old one: run
  `pki sign` again.
