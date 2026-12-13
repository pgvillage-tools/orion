---
title: PostgreSQL TLS
summary: The certificates of PostgreSQL from the CA of Orion, TLS between clients and PostgreSQL through the proxy, and between the instances
authors:
  - Sebas Mannem
date: 2026-11-29
---

# PostgreSQL TLS

PostgreSQL itself does the TLS of a cluster that Orion manages, as described in the
[PostgreSQL documentation](https://www.postgresql.org/docs/current/ssl-tcp.html). This page is about the connections
to PostgreSQL. For the certificates of the api and the cli, see [Certificates](../api/certificates.md); for the
store, see [The store](../deploy/store.md#tls-and-client-certificates).

## Certificates from Orion

TLS is on by default. Every keeper makes its own private key, which never leaves its host, and puts a certificate
request in the store, with the names it needs. The cli signs the pending requests with the `postgres` intermediate,
and gives the certificates back through the api, which stores them for the keepers. The keeper installs its
certificate, sets the `ssl` parameters, and reloads PostgreSQL.

```bash
orion-cli pki sign --dry-run
# Keeper keeper1 requested a certificate at 2026-12-12T10:00:00Z for: db1, db1.example.com, localhost, 10.0.0.11, 127.0.0.1, ::1

orion-cli pki sign
# Keeper keeper1 requested a certificate at 2026-12-12T10:00:00Z for: db1, db1.example.com, localhost, 10.0.0.11, 127.0.0.1, ::1
# Passphrase for the CA keys:
# Created the intermediate postgres in /home/me/.orion/cli/ca/postgres
# Signed the certificate of keeper keeper1: valid until 2027-12-12T10:05:00Z (serial 4d2e…)
```

- **PostgreSQL waits for its certificate.** A new keeper doesn't start PostgreSQL before its certificate is signed
  (`postgres waits for its certificate` in its log). `--pg-start-without-tls` starts it without TLS until then; a
  running PostgreSQL keeps running.
- **The keeper sets** `ssl`, `ssl_cert_file`, `ssl_key_file` and `ssl_ca_file` (the root of the PKI) itself, over
  what `pgParameters` has. The files are in `<data-dir>/tls` of the keeper (`--pg-tls-dir`), outside the data directory
  of PostgreSQL: `server.crt` (the certificate with the `postgres` intermediate), `server.key`, `root.crt`, and
  `request.key` while a request is pending.
- **The names** the keeper asks for: the name and the fully qualified name of its host, `localhost`, its IP addresses,
  `127.0.0.1`, `::1`, `--pg-listen-address` and `--pg-advertise-address`, the addresses of the proxies (see below),
  and the names in `pgTLSNames` of the cluster spec, e.g. a virtual IP or a load balancer in front of the proxies (see
  [Which names the certificate needs](#which-names-the-certificate-needs)):

    ```bash
    orion-cli update --patch '{"pgTLSNames": ["db.example.com", "10.0.0.100"]}'
    ```

    Names a certificate can't have, like a host name with an `_`, are left out.
- **Renewal**: the keeper asks for a new certificate when a name it needs is missing from its certificate, and at 2/3
  of its validity. A name that is gone doesn't need a new one. It keeps the current certificate until the new one is
  signed, then reloads PostgreSQL: no restart. Run `orion-cli pki sign` again then.
- **A separate intermediate.** The `postgres` intermediate only signs certificates of PostgreSQL (common name
  `orion-postgres`), so a certificate of a keeper never passes as the api. `pki sign` creates it, signed by the root,
  the first time it signs (`--intermediate-validity`, default `3y`). Clients verify PostgreSQL with the root
  (`~/.orion/cli/ca.crt` of the cli).
- **Check the names** with `--dry-run`: it lists the pending requests without signing them. A request for another
  common name, or without names, isn't signed. `--leaf-validity` (default `1y`) sets the validity of the certificates.
- **Without anyone at a terminal**, e.g. from a timer on the host with the CA keys, give the passphrase with
  `--ca-passphrase-file` or `ORIONCLI_CA_PASSPHRASE`. Then a keeper gets its certificate shortly after it asks for
  one. That keeps the CA keys online on that host: protect it like the CA directory itself.
- **When a keeper makes a new request while the cli signs**, the api refuses the certificate for the old one: run
  `pki sign` again.
- **The kubernetes store** doesn't hold certificate requests: there, bring your own certificates
  (`--pg-tls=false`).

Connect with TLS, verified against the root of the PKI:

```bash
psql "host=db.example.com port=25432 user=postgres dbname=postgres sslmode=verify-full sslrootcert=$HOME/.orion/cli/ca.crt"
```

## Which names the certificate needs

The proxy forwards the TCP connection as it is, so the TLS handshake happens between the client and PostgreSQL. With
`sslmode=verify-full`, the client checks that the certificate has the name it connects to. That is the address of the
proxies, not of the instances.

- **The proxies** publish the addresses clients connect to them with, and every keeper adds those to its
  certificate: `--advertise-address` of the proxy (comma separated, e.g. its host name and a virtual IP), else its
  `--listen-address`, or its host name when it listens on all addresses (`0.0.0.0`). A new proxy gets the keepers to
  request new certificates: sign them with `orion-cli pki sign`. A proxy that is gone keeps its address on the
  current certificates, until they are renewed.
- **What is in front of the proxies**, like the name of a load balancer or the Kubernetes Service (see
  [Deployment layouts](../deploy/layouts.md)), goes in `pgTLSNames`, unless a proxy advertises it.

!!! note "This may change"
    How the proxies get their names on the certificates is a first version. It may change when Orion takes on more
    of the routing: the proxies, managing virtual IPs, a connection pooler (bouncer) in front of PostgreSQL. Until
    then, `--advertise-address` and `pgTLSNames` are the way to get those names on the certificates.

Replication connects to the instances directly, on their listen address, which every keeper has on its certificate.

## Require TLS

The keeper writes `pg_hba.conf` (see [Custom pg_hba entries](pg-hba.md)). To refuse connections without TLS:

- the entries of the keeper (for the superuser, replication and `pg_rewind`, and the default entry for everyone
  without `pgHBA`) are `hostssl` once the keeper has its certificate from Orion. Before that, and with
  `--pg-tls=false`, they are `host`. `--pg-su-connection-type` and `--pg-repl-connection-type` set another type;
- use `hostssl` in your own entries in `pgHBA`, e.g. `hostssl all all 0.0.0.0/0 scram-sha-256`.

## Between the instances

Standbys connect to the primary, for replication (`primary_conninfo` and `pg_basebackup`) and for `pg_rewind`, with the
sslmode in `--pg-repl-ssl-mode` of the keeper. By default, a keeper that has its certificate from Orion verifies the
primary: `sslmode=verify-full`, with `root.crt` in its TLS directory as `sslrootcert`. The certificate of the primary
has the address it advertises (`--pg-advertise-address`, else `--pg-listen-address`), so use an address that a
certificate can have: a host name without an underscore, or an IP address. Until a keeper has its certificate (with
`--pg-start-without-tls`, or with `--pg-tls=false`), the default is `prefer`: TLS when the primary has it turned on,
without verifying the certificate.

Set `--pg-repl-ssl-mode` to choose another sslmode. With `verify-ca` or `verify-full`, a keeper with a certificate from
Orion verifies with the root of Orion; with `--pg-tls=false`, put the CA in `~/.postgresql/root.crt` of the user that
runs the keeper (`postgres`), or set `PGSSLROOTCERT` in its environment.

## Bring your own certificates

To use certificates of another CA, start the keepers with `--pg-tls=false`: they make no key or request, and don't set
the `ssl` parameters. Put the certificate files on every host that runs a keeper, at the same path, and set the
parameters in the cluster spec (see [PostgreSQL parameters](postgres-parameters.md)):

```bash
orion-cli update --patch '{"pgParameters": {
  "ssl": "on",
  "ssl_cert_file": "/etc/orion/pg-tls/server.crt",
  "ssl_key_file": "/etc/orion/pg-tls/server.key",
  "ssl_ca_file": "/etc/orion/pg-tls/ca.crt"
}}'
```

- Every instance gets the same parameters, so any instance can become the primary. The certificate is usually the same
  on every host too, with the names of all of them and of what is in front of the proxies.
- Keep the files outside the data directory: the keeper creates it with `initdb` or as a copy of the primary (see
  [Standby resync](resync.md)), so the files can't be there before the instance starts.
- The key file must belong to the user that runs PostgreSQL, with mode `0600` (or `0640` with group root).
- Changing `ssl` and the files only needs a reload, which the keeper does. To renew the certificate, replace the files
  on every host, then reload: change a parameter, or run `SELECT pg_reload_conf()` on each instance.
