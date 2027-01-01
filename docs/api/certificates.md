---
title: Certificates for the api and the cli
summary: Create the CA and the certificates of the Orion api and cli with orion-cli pki init, and run the api with them
authors:
  - Sebas Mannem
date: 2026-11-07
---

# Certificates for the api and the cli

The Orion api only accepts TLS connections with a client certificate (mTLS). This page describes how to create the
certificates with `orion-cli pki init`, and how to run the api and the cli with them. For the design behind it, see
[TLS and bootstrap design](bootstrap-design.md).

## TL;DR

On the machine where you run the cli:

```bash
orion-cli pki init --host orion-api.example.com
# Passphrase for the CA keys:
# Repeat the passphrase:
```

Copy `~/.orion/api` to the api host (e.g. to `/etc/orion/api`), and start the api:

```bash
orion-api --pki-dir /etc/orion/api --cluster-name mycluster --store-backend etcdv3
```

The private key must be readable for the user that runs the api. In a container, see
[Running the api in a container](#running-the-api-in-a-container).

Check the connection from the cli, and create a cluster:

```bash
orion-cli --host orion-api.example.com connect
# Connected to the api as orion-cli (client-certificate)
orion-cli init           # a new cluster with the default settings; or pass a cluster spec
orion-cli status
```

## What `orion-cli pki init` creates

```text
Root CA
├── server intermediate
│   └── orion-api      (server certificate of the api)
└── api-clients intermediate
    └── orion-cli      (client certificate of the cli)
```

| Directory | File | Contents |
|-----------|------|----------|
| `~/.orion/api` (`--api-dir`) | `server.crt` | The server certificate of the api, followed by the server intermediate |
| | `server.key` | The private key of the server certificate |
| | `client-ca.crt` | The api-clients intermediate: the api only accepts client certificates signed by it |
| `~/.orion/cli` (`--pki-dir`) | `tls.crt`, `tls.key` | The client certificate of the cli, and its private key |
| | `ca.crt` | The root, to verify the api |
| | `ca/` | The certificates and private keys of the root and the intermediates |

- Private keys are only readable for their owner (mode `0600`).
- The api directory has no CA key. The CA keys in `~/.orion/cli/ca` are encrypted with a passphrase (see
  [The passphrase of the CA keys](#the-passphrase-of-the-ca-keys)). Keep the directory and the passphrase safe:
  whoever has both can create certificates that the api accepts.
- The keys of the api and the cli certificates are not encrypted: the api and the cli use them without asking for a
  passphrase.
- `orion-cli pki init` doesn't overwrite existing files, unless you add `--force`.
- A third intermediate, `postgres`, signs the server certificates of PostgreSQL. `orion-cli pki sign` creates it
  (signed by the root, in `ca/postgres`) the first time it signs: see
  [PostgreSQL TLS](../operations/postgres-tls.md).
- A fourth intermediate, `etcd-clients`, signs the client certificates for etcd. `orion-cli pki issue` creates it (in
  `ca/etcd-clients`) the first time it issues an etcd certificate: see
  [The store](../deploy/store.md#certificates-from-the-orion-ca).

### Options

| Option | Default | Description |
|--------|---------|-------------|
| `--host`, `-H` | The configured api host | Added to the api certificate. |
| `--api-san` | | Extra names or IP addresses for the api certificate (can be repeated), e.g. a load balancer or a Kubernetes Service name. |
| `--api-dir` | `~/.orion/api` | Where the api files are stored. |
| `--pki-dir` | `~/.orion/cli` | Where the cli files are stored. |
| `--key-algorithm` | `ecdsa-p256` | `ecdsa-p256`, `rsa-2048`, `rsa-3072` or `rsa-4096`. |
| `--root-validity` | `5y` | Validity of the root. Accepts years (`y`), days (`d`) and Go durations (e.g. `8760h`). |
| `--intermediate-validity` | `3y` | Validity of the intermediates. |
| `--leaf-validity` | `1y` | Validity of the api and cli certificates. |
| `--force` | | Overwrite existing files. |
| `--ca-passphrase-file` | | File with the passphrase for the CA keys (`-` for stdin). |
| `--org` | `PGVillage` | Organisation (O) in the subject of the certificates. |
| `--country` | | Two letter country code (C), e.g. `NL`. |
| `--state` | | State or province (ST). |
| `--locality` | | Locality or city (L). |

The api certificate is always valid for `localhost`, `127.0.0.1` and `::1`.

All certificates get the same subject (`--org`, `--country`, `--state` and `--locality`), each with its own common
name (CN), e.g. `orion-api` and `orion-cli`. There is no option for the organisational unit (OU) on purpose: the api
uses the OUs of a client certificate as the groups of the client.

### The passphrase of the CA keys

The private keys of the root and the intermediates are encrypted with a passphrase of at least 8 characters. The cli
takes the first of:

1. the file in `--ca-passphrase-file` (one trailing newline is removed; `-` reads stdin);
2. the environment variable `ORIONCLI_CA_PASSPHRASE`;
3. a prompt on the terminal (twice, to catch typos).

Without a terminal and without 1 or 2 (e.g. in a script), `pki init` fails and writes nothing.

The keys are standard encrypted PKCS#8 (PBES2: PBKDF2-HMAC-SHA256 and AES-256-CBC, what OpenSSL 3 writes by default),
so other tools can use them with the passphrase, e.g.:

```bash
openssl pkey -in ~/.orion/cli/ca/root.key -noout -text
# Enter pass phrase for /home/me/.orion/cli/ca/root.key:
```

## Running the api

| Option | Environment variable | Default | Description |
|--------|----------------------|---------|-------------|
| `--port` | `ORIONAPI_PORT` | `8443` | The api: TLS, a client certificate is required. |
| `--probe-port` | `ORIONAPI_PROBE_PORT` | `8080` | `/livez`, `/readyz`, `/status` and `/metrics`: plain HTTP, no authentication. |
| `--shutdown-delay` | `ORIONAPI_SHUTDOWN_DELAY` | `5s` | On SIGTERM, the time `/readyz` returns 503 before the api stops. |
| `--pki-dir` | `ORIONAPI_PKI_DIR` | `~/.orion/api` | The directory with `server.crt`, `server.key` and `client-ca.crt`. |
| `--tls-cert-file` | `ORIONAPI_TLS_CERT_FILE` | `<pki-dir>/server.crt` | Use another file for the server certificate. |
| `--tls-key-file` | `ORIONAPI_TLS_KEY_FILE` | `<pki-dir>/server.key` | Use another file for the private key. |
| `--tls-ca-file` | `ORIONAPI_TLS_CA_FILE` | `<pki-dir>/client-ca.crt` | Use another file for the CA of the client certificates. |
| | `ORIONAPI_BOOTSTRAP_SECRET` | Generated and logged | The secret for [bootstrap mode](#starting-without-certificates). |
| `--bootstrap-secret-file` | `ORIONAPI_BOOTSTRAP_SECRET_FILE` | | A file with the secret for bootstrap mode, instead of the environment variable. |
| `--bootstrap-secret-ttl` | `ORIONAPI_BOOTSTRAP_SECRET_TTL` | `24h` | How long the secret of bootstrap mode is valid. |
| `--rebootstrap` | `ORIONAPI_REBOOTSTRAP` | | Start a new bootstrap when the cli didn't confirm the last one. |
| `--advertise-address` | `ORIONAPI_ADVERTISE_ADDRESS` | The hostname and `--port` | Where clients reach the api port (host, or host:port), in the [list of apis](endpoints.md#apis) of the cluster. Set it when the hostname isn't what clients use. |

- Without any of its three files in `--pki-dir` (and none set with `--tls-*-file`), the api starts in bootstrap mode:
  see [Starting without certificates](#starting-without-certificates). With only a part of them, it doesn't start.
- The api loads new certificate files without a restart. It checks the files every minute, and right away on
  SIGHUP (e.g. `kill -HUP <pid>`, or `docker kill --signal HUP <container>`). It only switches when the certificate,
  the key and the CA belong together, and the certificate is valid now. Otherwise it keeps the certificates it has,
  and logs a warning with the reason, e.g. while you copy the files one by one. Open connections keep the certificates
  they started with; new connections get the new ones. A Kubernetes Secret that changes is picked up the same way.
- At start, the api also starts with a certificate that expired (it logs a warning), so the certificate can still be
  renewed; it never switches to one that isn't valid.
- At start, and once a day, the api logs a warning for every certificate it loaded that expires within 30 days.
- The cli warns on stderr when its client certificate, the api certificate or one of their chains expires within 30
  days; the output and the exit code stay the same. With an expired certificate it stops with an error that names it.
- The private key (`server.key`) must be readable for the user that runs the api, and for nobody else.

### Running the api in a container

The api image reads its certificates from `/etc/orion/api` (`ORIONAPI_PKI_DIR`), and runs as user `orion`, uid 1000.
Mount the directory with the api files there, read-only, and give it to uid 1000. `orion-cli pki init` creates it
with mode `0700`, and the key with `0600`: keep those, so only the api can read the key.

```bash
sudo chown -R 1000 /etc/orion/api
docker run -d -p 8443:8443 -p 8080:8080 \
  -v /etc/orion/api:/etc/orion/api:ro \
  -e ORIONAPI_STORE_ENDPOINTS=http://etcd:2379 \
  orion-api
```

- Owned by root (e.g. after `sudo cp -r`), the api can't read the directory or the key, and stops with
  `permission denied`.
- On a host with SELinux (Fedora, RHEL), add `,z` to the mount (`-v /etc/orion/api:/etc/orion/api:ro,z`), or the api
  can't read any file in it.
- On Kubernetes, mount them from a Secret. Its files are owned by root, with the pod's `fsGroup` as group: set
  `fsGroup: 1000` in the pod's security context, and `defaultMode: 0440` on the volume.

## Starting without certificates

Instead of creating the certificates with `orion-cli pki init` and copying the api files, you can start the api
without any certificates, and let the cli bootstrap it over the network. The api then creates the CA and all
certificates, hands the CA keys over to the cli (encrypted to a key only the cli has), and deletes them. For how this
works and why it is safe, see [Bootstrap](bootstrap-design.md#bootstrap).

Start the api with an empty, writable `--pki-dir`, and a secret of at least 20 characters (or none: the api then
generates one and logs it once, at warn level):

```bash
export ORIONAPI_BOOTSTRAP_SECRET="$(openssl rand -base64 24)"
orion-api --pki-dir /var/lib/orion/api --cluster-name mycluster --store-backend etcdv3

# on the api host, or with --host: the probe port shows the mode (no certificates needed)
orion-cli probe --host localhost
# Probe port: localhost:8080
# Live:       yes
# Ready:      yes
# Mode:       bootstrap
```

Bootstrap it from the machine where you run the cli, with the same secret:

```bash
export ORIONCLI_BOOTSTRAP_SECRET=...   # or --bootstrap-secret-file, or a prompt
orion-cli bootstrap --host orion-api.example.com --api-san orion.example.com
# Passphrase for the CA keys:
# Repeat the passphrase:
# Created the bootstrap key pair in /home/me/.orion/cli
# The api proved that it has the bootstrap secret
# Stored the certificates and the CA keys in /home/me/.orion/cli
# The api is in normal mode and deleted the CA keys: the bootstrap is done
```

- The cli stores the same files as `orion-cli pki init`, with the CA keys encrypted with the passphrase. It refuses to
  start when one of them exists already.
- The api certificate gets the hostname and the addresses of the api host, the host of `--base-url`, and the names in
  `--api-san` (e.g. a load balancer or a DNS alias), on top of `localhost`, `127.0.0.1` and `::1`.
- `orion-cli bootstrap` takes the same subject options as `pki init` (`--org`, `--country`, `--state` and
  `--locality`). The api puts that subject on all certificates, and the cli checks it did.
- The secret can be used once, and is valid for `--bootstrap-secret-ttl` (24 hours) from the start of bootstrap mode.
  The api keeps it (and its expiry) across restarts until it is used up or expired; a generated secret is stored in
  `<pki-dir>/bootstrap-state.json` (mode `0600`) for that.
- After 5 wrong secrets within a minute, the api refuses bootstrap requests for the rest of that minute.
- When the last step (the confirmation) failed, run `orion-cli bootstrap confirm`. When the cli lost its files before it
  confirmed, restart the api with `--rebootstrap` to start over; after the confirmation, `--rebootstrap` changes
  nothing.
- The api creates `--pki-dir` when it doesn't exist, only accessible by its owner (`0700`), and the missing parents
  like `mkdir -p` (`0755`): other services, like a keeper running as `postgres`, can keep their directories next to it.
- The api needs to write to `--pki-dir`: in a container, mount a writable volume owned by uid 1000, not a read-only
  directory or a Kubernetes Secret. Bootstrap the first api of a cluster like this; the others join it
  (see below).

### Several apis

Every api of a cluster starts the same way, in bootstrap mode with a secret of its own. Bootstrap the first one as
above; bootstrap every other one with `--join`, from the cli that has the CA keys:

```bash
export ORIONCLI_BOOTSTRAP_SECRET=...   # the secret of this api
orion-cli bootstrap --join --host orion-api2.example.com --api-san orion.example.com
# Passphrase for the CA keys:
# The api proved that it has the bootstrap secret
# Signed the certificate of the api, for orion-api2, 10.0.0.12, ..., orion.example.com
# The api is in normal mode with a certificate of the PKI of the cluster: the join is done
```

- The api makes its own key and gets a certificate signed by the server intermediate: no CA key leaves the cli, and
  the cli keeps the files it has.
- The api checks that the root is the one of the cluster: the first api claimed it in the store. A plain
  `orion-cli bootstrap` against another api is refused, since it would make a second CA. See
  [Several apis](bootstrap-design.md#several-apis).
- The cli uses every api with the same client certificate.
- `orion-cli apis` lists the apis of the cluster: every api publishes where clients reach it (`--advertise-address`)
  in the store. Give every api an address the cli can reach.
- The cli keeps every api up to date: `pki renew intermediate api-clients` gives the new api client intermediate to
  every api before it renews its own client certificate, `pki renew intermediate server` renews the certificate of
  every api that isn't signed by the new intermediate yet, and `pki renew api --all` renews the certificate of every
  api. When an api was unreachable, `orion-cli pki sync` gives it the current api client intermediate later.

### Probe port

| Endpoint | Returns |
|----------|---------|
| `/livez` | 200 as long as the api process serves requests. It doesn't check the store. Use it for the liveness probe. |
| `/readyz` | 200 when the api serves, isn't shutting down and its store answers within a second; 503 otherwise. Use it for the readiness probe and load balancers. |
| `/status` | The mode of the api: `{"mode":"normal"}`, or `{"mode":"bootstrap"}` while it waits for `orion-cli bootstrap`. |
| `/metrics` | Prometheus metrics, see below. |

The probes follow the Kubernetes conventions: a store outage makes the api not ready (Kubernetes stops sending
requests to it), but doesn't make Kubernetes restart it, which wouldn't fix the store. On SIGTERM the api returns 503
on `/readyz` for `--shutdown-delay`, so load balancers stop sending requests, and then finishes the running requests
and stops. Keep `terminationGracePeriodSeconds` (30s by default) above the shutdown delay plus 10 seconds.

```yaml
livenessProbe:
  httpGet: {path: /livez, port: 8080}
readinessProbe:
  httpGet: {path: /readyz, port: 8080}
```

### Metrics

`/metrics` on the probe port returns the metrics of the api in the Prometheus format. The api doesn't use
`--metrics-listen-address`, which the other components use for their metrics.

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `orion_api_certificate_expiry_timestamp_seconds` | gauge | `common_name`, `serial`, `ca` | Expiry of each certificate the api serves with (its certificate, its chain and the CA of the clients), in seconds since the unix epoch. |
| `orion_api_requests_total` | counter | `method`, `route`, `code` | Requests on the api port, after authentication. `route` is the path of the route, e.g. `/v1/cluster/keepers/{uid}`. |
| `orion_api_request_duration_seconds` | histogram | `method`, `route` | Duration of those requests. |
| `orion_cluster_identifier` | gauge | `cluster_name`, `component` | Always 1, with `component="api"`. The other components have it too. |

The api also serves the standard Go and process metrics (`go_*`, `process_*`).

To alert on certificates that expire within 30 days:

```yaml
- alert: OrionAPICertificateExpiresSoon
  expr: orion_api_certificate_expiry_timestamp_seconds - time() < 30 * 24 * 3600
  labels:
    severity: warning
  annotations:
    summary: "Certificate {{ $labels.common_name }} of the orion api expires within 30 days"
```

The metric shows the certificates the api serves with, not the files on disk. After you renew the certificates,
the alert clears once the api loaded the new files (within a minute, or right away on SIGHUP).

## Listing the certificates

`orion-cli pki list` shows the certificates in `--pki-dir` (the client certificate of the cli, the intermediates and
the root), and the certificates the api sends (its server certificate and the server intermediate), with their expiry:

```text
$ orion-cli pki list
SOURCE  FILE                   COMMON NAME    ISSUER         SERIAL      EXPIRES           STATUS
cli     tls.crt                orion-cli      api-clients    35432de4…   2027-11-26 07:31  valid (364d left)
cli     ca/api-clients/ca.crt  api-clients    Orion root CA  66d5f6ac…   2029-11-25 07:31  valid (1094d left)
cli     ca/server/ca.crt       server         Orion root CA  27b29d88…   2029-11-25 07:31  valid (1094d left)
cli     ca/root.crt            Orion root CA  Orion root CA  b9783946…   2031-11-25 07:31  valid (1824d left)
api     -                      orion-api      server         5e0c1a7d…   2027-11-26 07:31  valid (364d left)
api     -                      server         Orion root CA  27b29d88…   2029-11-25 07:31  valid (1094d left)

The certificate of the api at orion-api.example.com:8443 is trusted by the root of the cli
```

- **The serials** are shortened in this example; the cli prints them in full (hex).
- **The status** is `valid`, `expires soon` (within 30 days), `expired` or `not valid yet`.
- **For the api**, the cli only does a TLS handshake. It doesn't send its client certificate and needs no
  passphrase, so the list also works when the certificate of the cli or of the api expired. It then checks the
  certificates of the api against the root in `--pki-dir`, for the api host, and says when they don't match (e.g.
  `certificate signed by unknown authority` for an api of another CA).
- **`--local`** lists only the files in `--pki-dir`, without connecting to the api.
- **`--format json`** prints the certificates and the result of the check as JSON.
- When the api can't be reached, the cli lists its own certificates and exits with an error.

## Renewing the certificates

The cli has the keys of the CA, so renewals go through the cli. A renewal keeps the CA: certificates of the same CA
keep working. Don't start a new bootstrap or `pki init --force` when a certificate expires: that creates a new CA,
and the api and the cli of the old one no longer trust each other.

### The client certificate of the cli

```bash
orion-cli pki renew cli
# Passphrase for the CA keys:
# Renewed the client certificate orion-cli in /home/me/.orion/cli: valid until 2027-11-26T07:31:00Z (serial 5e0c…)
```

- **A new key and certificate**, with the same subject, signed by the api client intermediate in `--pki-dir`
  (`ca/api-clients`). The api accepts it right away: nothing changes on the api.
- **An expired certificate can be renewed.** It must be signed by that intermediate, so a certificate of another CA
  is refused, and nothing is changed.
- **The passphrase** decrypts the key of the intermediate: from `--ca-passphrase-file`, `ORIONCLI_CA_PASSPHRASE` or
  a prompt, like `pki init`. With a wrong passphrase, nothing is changed.
- **`--leaf-validity`** (default `1y`) sets the validity, **`--key-algorithm`** the algorithm of the new key (default:
  that of the current key).
- **The certificate never outlives the intermediate.** When the intermediate expires first, the cli warns: renew the
  intermediate then (see [The intermediates](#the-intermediates)).

Only the cli that created the CA (with `pki init` or `bootstrap`) has the intermediate, in `--pki-dir/ca`. The key
and the certificate are replaced one after the other, each atomically; when writing the certificate fails, the cli
puts the previous key back.

### The server certificate of the api

Online, on the api itself:

```bash
orion-cli pki renew api
# Passphrase for the CA keys:
# Renewed the api certificate orion-api in the api at orion-api.example.com:8443: valid until 2027-11-26T07:31:00Z (serial 1f3a…)
# Names on the certificate: orion-api, localhost, 127.0.0.1, ::1, orion-api.example.com
# The api serves new connections with it; its private key never left the api
```

1. The cli checks the certificate the api serves with now against its root.
2. The api creates a new private key, keeps it in memory, and sends a certificate request for it
   (`POST /v1/pki/api/csr`).
3. The cli checks the request (signed by its key, for `orion-api`), and signs it with the server intermediate.
4. The api checks the certificate: for its new key, signed by the intermediate it has, a server certificate for
   `orion-api`, valid now. It writes the certificate and the key to its files, and serves new connections with them
   (`PUT /v1/pki/api/certificate`).
5. The cli connects again, and checks that the api serves the new certificate.

- **The private key of the api never leaves the api.** The cli only sees the request and signs it.
- **Only the cli can renew:** the api answers 403 to a client certificate with another common name than
  `orion-cli`.
- **The key of a request waits 10 minutes** for its certificate, in memory only. A new request replaces it. After a
  restart of the api, run the renewal again.
- **The names** of the certificate the api serves with are kept. On top come `localhost`, `127.0.0.1`, `::1`, the
  configured api host (`--host`) and the names in `--api-san`. The cli prints the names.
- **The api must have a valid certificate.** When it expired, the cli can't tell the real api from someone who has
  an old key of it, so it refuses: renew it offline. The cli also refuses an api of another CA.
- **The api must be able to write its files.** With a read-only `--pki-dir` (e.g. a Kubernetes Secret), the api
  refuses the certificate and keeps its own: renew offline, and update the Secret.
- **The intermediate stays the same.** To change it, renew the intermediate (see
  [The intermediates](#the-intermediates)).
- `--key-algorithm` sets the algorithm of the new key (default: that of the current key of the api);
  `--leaf-validity` and the passphrase work like for the cli certificate.

Offline, in a directory that you copy to the api:

```bash
orion-cli pki renew api --api-dir ~/.orion/api
# Passphrase for the CA keys:
# Renewed the api certificate orion-api in /home/me/.orion/api: valid until 2027-11-26T07:31:00Z (serial 1f3a…)
# Names on the certificate: orion-api, localhost, 127.0.0.1, ::1, orion-api.example.com
# Copy server.crt, server.key and client-ca.crt to the --pki-dir of the api: it loads them within a minute, or right away on SIGHUP
```

Then copy the three files to the `--pki-dir` of the api, e.g.:

```bash
scp ~/.orion/api/server.crt ~/.orion/api/server.key ~/.orion/api/client-ca.crt orion-api.example.com:/etc/orion/api/
```

- **The same files as `pki init`:** a new key and certificate, signed by the server intermediate in `--pki-dir`
  (`ca/server`), followed by that intermediate, and the api client intermediate as `client-ca.crt`. The cli makes
  the private key, and you copy it to the api, like after `pki init`.
- **The names** of the certificate in `--api-dir` are kept, when there is one, with the same extra names as online.
- **`--api-dir` must hold the files of this CA**, or be empty (e.g. for a new api host). Files of another CA are
  refused, and nothing is changed. Like `pki init`, the cli refuses an `--api-dir` that contains its CA directory.
- **The api loads the new files without a restart** (see [Running the api](#running-the-api)). It only switches when
  the three files belong together, so copying them one by one is safe.
- This also renews an expired api certificate.

### The intermediates

The intermediates expire after 3 years (`--intermediate-validity` of `pki init`), and the certificates they sign
never outlive them. Renew an intermediate before it expires, together with the certificates it signs. Online, on the
api, without a restart:

```bash
orion-cli pki renew intermediate server
# Passphrase for the CA keys:
# Renewed the api certificate orion-api in the api at orion-api.example.com:8443: valid until 2027-11-26T07:31:00Z (serial 1f3a…)
# Names on the certificate: orion-api, localhost, 127.0.0.1, ::1, orion-api.example.com
# The api serves new connections with it; its private key never left the api
# Renewed the intermediate server in /home/me/.orion/cli/ca/server: valid until 2029-11-26T07:31:00Z (serial 7b21…)

orion-cli pki renew intermediate api-clients
# Passphrase for the CA keys:
# Renewed the intermediate api-clients in /home/me/.orion/cli/ca/api-clients: valid until 2029-11-26T07:31:00Z (serial 3c9d…)
# The api accepts client certificates of 2 api client intermediate(s) now, the new one first
# Renewed the client certificate orion-cli in /home/me/.orion/cli: valid until 2027-11-26T07:31:00Z (serial 5e0c…)
# The api accepts the new client certificate
```

- **`server`:** the api gets a new certificate signed by the new intermediate, like `pki renew api` (online): the api
  makes the key, the cli signs the request. The cli sends the root along: the api has no root, and takes the new
  intermediate when the root signed both the intermediate it has and the new one.
- **`api-clients`:** the api gets the new intermediate, also checked against the root, and accepts client
  certificates signed by it and by the one before it, while that one is valid (`client-ca.crt` holds both, the new one
  first). Then the cli renews its own client certificate, and checks that the api accepts it.
- **The cli only stores the new intermediate after the api took it.** When the api refuses it, or the connection
  breaks, nothing changed: run the command again.
- **The api must have a valid certificate** and accept the cli, like for the online renewal of the api certificate;
  with a read-only `--pki-dir` (e.g. a Kubernetes Secret), renew offline.

Offline, in a directory that you copy to the api:

```bash
orion-cli pki renew intermediate server --api-dir ~/.orion/api
# Passphrase for the CA keys:
# Renewed the intermediate server in /home/me/.orion/cli/ca/server: valid until 2029-11-26T07:31:00Z (serial 7b21…)
# Renewed the api certificate orion-api in /home/me/.orion/api: valid until 2027-11-26T07:31:00Z (serial 1f3a…)
# Names on the certificate: orion-api, localhost, 127.0.0.1, ::1, orion-api.example.com
# Copy server.crt, server.key and client-ca.crt to the --pki-dir of the api: it loads them within a minute, or right away on SIGHUP

orion-cli pki renew intermediate api-clients --api-dir ~/.orion/api
# Passphrase for the CA keys:
# Renewed the intermediate api-clients in /home/me/.orion/cli/ca/api-clients: valid until 2029-11-26T07:31:00Z (serial 3c9d…)
# Renewed the client certificate orion-cli in /home/me/.orion/cli: valid until 2027-11-26T07:31:00Z (serial 5e0c…)
# Copy /home/me/.orion/api/client-ca.crt to the --pki-dir of the api: it loads it within a minute, or right away on SIGHUP. Until then, the api refuses the new client certificate of the cli
```

- **A new key and certificate** for the intermediate, with the same subject, signed by the root in `--pki-dir`
  (`ca/root.crt`). The key is encrypted with the passphrase of the CA keys, like the current one. The cli and the
  api keep trusting the same root: nothing changes for them.
- **The certificates it signs are renewed too:** they don't chain to the new key.
    - `server`: the server certificate of the api, written to `--api-dir`, like `pki renew api --api-dir`. The new
      intermediate goes with it in `server.crt`.
    - `api-clients`: the client certificate of the cli, in `--pki-dir`, like `pki renew cli`. The new intermediate
      is written to `--api-dir` as `client-ca.crt`: the api only accepts client certificates signed by it. **Until
      the api has the new `client-ca.crt`, it refuses the cli**: copy it right away.
- **The current certificate of the intermediate is kept** as `ca/<intermediate>/previous.crt`. `pki renew cli` and
  `pki renew api` still renew certificates it signed: when the renewal stops halfway, run them to finish it.
- **`--intermediate-validity`** (default `3y`) sets the validity of the intermediate, **`--leaf-validity`** (default
  `1y`) that of the certificates it signs, and **`--key-algorithm`** the algorithm of all new keys (default: that of
  each current key).
- **The intermediate never outlives the root.** When the root expires first, the cli warns. Renewing the root is not
  supported yet.
- Offline, copy the files in `--api-dir` to the api, which loads them without a restart. `client-ca.crt` then only
  holds the new intermediate.

## Using the cli

All cli commands that talk to the api log in with the client certificate in `--pki-dir` (default `~/.orion/cli`).
`orion-cli connect` checks the connection: it calls `/v1/whoami`, which returns the identity the api sees.

You can also use another client, e.g. curl:

```bash
curl --cacert ~/.orion/cli/ca.crt --cert ~/.orion/cli/tls.crt --key ~/.orion/cli/tls.key \
  https://orion-api.example.com:8443/v1/whoami
```

## Troubleshooting

| Error | Cause |
|-------|-------|
| `certificates not found` (api) | The files are not in `--pki-dir`. Run `orion-cli pki init`, and copy the api files. |
| `permission denied` (api) | The api can't read its key or certificates: see [Running the api in a container](#running-the-api-in-a-container). |
| `client certificate not found` (cli) | The files are not in the `--pki-dir` of the cli. Run `orion-cli pki init`. |
| `certificate signed by unknown authority` | The cli and the api use certificates of different CAs. Copy the api files of the same `pki init` to the api. |
| `certificate is valid for ..., not ...` | The name you connect to is not on the api certificate. Add it with `--api-san`, and run `pki init --force`. |
| `tls: certificate required` (client) | The client didn't send a client certificate. |
