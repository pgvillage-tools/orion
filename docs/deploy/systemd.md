---
title: Orion with systemd
summary: Run etcd and the Orion keeper, sentinel, proxy and api as systemd services on bare metal or VMs, with the bootstrap and the first cluster
authors:
  - Sebas Mannem
date: 2026-12-10
---

# Orion with systemd

This page runs Orion on bare metal or virtual machines, with a systemd service per component: etcd, and per cluster a
keeper, a sentinel, a proxy and the api. It is the reference for the Ansible role `ansible-role-orion`, the default
deployment of Orion: the role installs the same files, with the same names, owners and modes.

The unit files and the environment files on this page are in
[`examples/systemd`](https://github.com/pgvillage-tools/orion/tree/main/examples/systemd). To try Orion on one machine
first, see [Getting started](getting-started.md) or [Docker compose](compose.md).

## The hosts

| Hosts | Run | Count |
|-------|-----|-------|
| The database hosts | `orion-keeper@<cluster>` (with PostgreSQL), `orion-sentinel@<cluster>` and `orion-proxy@<cluster>` | Two or more: a primary and one or more standbys |
| The etcd hosts | `etcd` | Three (or five), see below |
| One host | `orion-api@<cluster>` | One per cluster, e.g. on one of the database hosts |
| Your workstation | `orion-cli` | Where you manage the cluster from |

See [Deployment layouts](layouts.md) for how clients reach the primary, with a load balancer or a virtual IP.

### How many etcd hosts, and where

etcd needs a majority of its members to work. Run an odd number of members, three or five, each in its own failure
domain (a server, an enclosure, a datacenter): when one domain is lost, the others still have the majority.

- **Two database hosts:** add a third host without a keeper. It runs etcd, and can run a sentinel, a proxy and the api
  too. Put it in its own failure domain: another server or enclosure when both database hosts are in one datacenter,
  a third location when they are in two datacenters.
- **Two datacenters, without a third location:** the datacenter with two of the three etcd members keeps the cluster
  running. When that datacenter is lost, the cluster stops, and you fail over by hand.

etcd can run on the database hosts. Give it a disk of its own there if you can: set `ETCD_DATA_DIR` (or only
`ETCD_WAL_DIR`) in `/etc/orion/etcd.env` to a directory on that disk, owned by `etcd`, mode `0700`, and let the unit
write there (it has `ProtectSystem=strict`) with a drop-in, `systemctl edit etcd`:

```ini
[Service]
ReadWritePaths=/srv/etcd
```

The example unit also gives etcd a higher I/O priority. See
[etcd next to PostgreSQL](store.md#etcd-next-to-postgresql).

### The network

| Port | On | From |
|------|----|------|
| `2379` | The etcd hosts | All Orion components |
| `2380` | The etcd hosts | The other etcd hosts |
| `5432` (`ORIONKEEPER_PG_PORT`) | The database hosts | The other keepers and the proxies |
| `25432` (`ORIONPROXY_PORT`) | The database hosts | The clients |
| `8443` (`ORIONAPI_PORT`) | The api host | `orion-cli` |
| `8080` (`ORIONAPI_PROBE_PORT`) | The api host | `orion-cli bootstrap`, health checks and Prometheus |

## The files

The cluster name is the instance name of the units: `orion-keeper@main` runs the keeper of the cluster `main`. A host
can run several clusters, each with its own instances and settings.

| Path | Owner | Mode | Contents |
|------|-------|------|----------|
| `/usr/local/bin/orion-*`, `/usr/local/bin/etcd` | root | `0755` | The binaries |
| `/etc/systemd/system/orion-{keeper,sentinel,proxy,api}@.service`, `etcd.service` | root | `0644` | The units |
| `/etc/orion/etcd.env` | root:etcd | `0640` | The settings of etcd |
| `/etc/orion/<cluster>/keeper.env` | root:postgres | `0640` | The settings of the keeper |
| `/etc/orion/<cluster>/{sentinel,proxy,api}.env` | root:orion | `0640` | The settings of the sentinel, the proxy and the api |
| `/etc/orion/<cluster>/pg-su-password`, `pg-repl-password` | root:postgres | `0640` | The passwords of the PostgreSQL superuser and the replication user |
| `/etc/orion/<cluster>/bootstrap-secret` | root:orion | `0640` | The secret of the bootstrap: remove it after the bootstrap |
| `/var/lib/orion/<cluster>/keeper` | postgres | `0700` | The data of the keeper and PostgreSQL |
| `/var/lib/orion/<cluster>/api` | orion | `0700` | The certificates of the api |
| `/var/lib/etcd` | etcd | `0700` | The data of etcd |
| `/run/postgresql` | postgres | `2775` | The unix socket of PostgreSQL (`--pg-socket-dir`) |

- **The users:** the keeper runs as `postgres` (PostgreSQL refuses to run as root), the sentinel, the proxy and the
  api as `orion`, etcd as `etcd`. None of them runs as root.
- **The directories in `/var/lib`** are created by systemd (`StateDirectory=`), owned by the user of the service, with
  mode `0700`. Their parents stay owned by root, with mode `0755`.
- **The socket directory** `/run/postgresql` (also `/var/run/postgresql`) is created by systemd too
  (`RuntimeDirectory=`), as in the PostgreSQL packages of Debian, so `psql` on the host finds the socket without `-h`.
  It stays when the keeper stops (`RuntimeDirectoryPreserve=yes`): the keepers of other clusters on the host use it
  too.
- **The settings** are environment variables: every option of a component is `ORION<COMPONENT>_<OPTION>`, e.g.
  `--pg-listen-address` of the keeper is `ORIONKEEPER_PG_LISTEN_ADDRESS`. See
  [Managing keepers](../operations/keepers.md#with-environment-variables) and the
  [command reference](../reference/commands/index.md).
- **The secrets** are in files, never in the environment files: the environment of a process can be read by its user
  and by root (`/proc/<pid>/environ`).

## Install

On every host, install the binaries (see [Installation](install.md)), and create the users:

```bash
useradd --system --home-dir /var/lib/orion --no-create-home --shell /usr/sbin/nologin orion   # database and api hosts
useradd --system --home-dir /var/lib/etcd --no-create-home --shell /usr/sbin/nologin etcd     # etcd hosts
```

The `postgres` user comes with the PostgreSQL packages. The keeper finds the PostgreSQL binaries of the packages
itself (see [Installation](install.md)); install the PostgreSQL server package, but don't start its own service (e.g.
`systemctl disable --now postgresql` on Debian): the keeper runs PostgreSQL.

Copy the units to `/etc/systemd/system`, and run `systemctl daemon-reload`.

## etcd

On every etcd host, with its own name and addresses in `/etc/orion/etcd.env`:

```ini title="/etc/systemd/system/etcd.service"
--8<-- "examples/systemd/etcd.service"
```

```bash title="/etc/orion/etcd.env"
--8<-- "examples/systemd/env/etcd.env"
```

Start etcd on all three hosts at about the same time: `systemctl start` waits until etcd is ready, which is when a
majority of the members runs. Then check it:

```bash
systemctl enable --now etcd
etcdctl --endpoints=http://10.0.0.21:2379,http://10.0.0.22:2379,http://10.0.0.23:2379 endpoint health
```

This etcd has no TLS and no authentication: keep it on a network only the Orion hosts can reach. A distribution
package of etcd brings its own unit and settings file: use those instead, with the same settings.

## The api, and the bootstrap

The api starts without certificates, in bootstrap mode, and waits for `orion-cli bootstrap` with the same secret. See
[Starting without certificates](../api/certificates.md#starting-without-certificates).

```ini title="/etc/systemd/system/orion-api@.service"
--8<-- "examples/systemd/orion-api@.service"
```

```bash title="/etc/orion/<cluster>/api.env"
--8<-- "examples/systemd/env/api.env"
```

On the api host:

```bash
install -d -m 0755 /etc/orion/main
openssl rand -base64 24 > /etc/orion/main/bootstrap-secret
chgrp orion /etc/orion/main/bootstrap-secret && chmod 0640 /etc/orion/main/bootstrap-secret
systemctl enable --now orion-api@main
orion-cli probe --host localhost --wait 1m   # Ready: yes, Mode: bootstrap
```

On your workstation, as yourself, with the same secret:

```bash
export ORIONCLI_BOOTSTRAP_SECRET=<the secret>
orion-cli bootstrap --host <the api host>
# Passphrase for the CA keys:
# Repeat the passphrase:
# ...
# The api is in normal mode and deleted the CA keys: the bootstrap is done
orion-cli connect --host <the api host>
```

The cli keeps its certificate and the CA keys (encrypted with the passphrase) in `~/.orion/cli`, and `connect` saves the
host in `~/.orion/config.yml` for the next commands. Then remove the secret on the api host: it can only be used once.

```bash
rm /etc/orion/main/bootstrap-secret
```

The api keeps working without the secret: after the bootstrap it starts with its certificates. Leave
`ORIONAPI_BOOTSTRAP_SECRET_FILE` in `api.env`, or remove it too.

## The keepers, sentinels and proxies

On every database host, with its own `ORIONKEEPER_UID` and addresses:

```ini title="/etc/systemd/system/orion-keeper@.service"
--8<-- "examples/systemd/orion-keeper@.service"
```

```bash title="/etc/orion/<cluster>/keeper.env"
--8<-- "examples/systemd/env/keeper.env"
```

```ini title="/etc/systemd/system/orion-sentinel@.service"
--8<-- "examples/systemd/orion-sentinel@.service"
```

```bash title="/etc/orion/<cluster>/sentinel.env"
--8<-- "examples/systemd/env/sentinel.env"
```

```ini title="/etc/systemd/system/orion-proxy@.service"
--8<-- "examples/systemd/orion-proxy@.service"
```

```bash title="/etc/orion/<cluster>/proxy.env"
--8<-- "examples/systemd/env/proxy.env"
```

The passwords must be the same on every keeper:

```bash
umask 077
printf '%s\n' '<superuser password>' > /etc/orion/main/pg-su-password
printf '%s\n' '<replication password>' > /etc/orion/main/pg-repl-password
chgrp postgres /etc/orion/main/pg-su-password /etc/orion/main/pg-repl-password
chmod 0640 /etc/orion/main/pg-su-password /etc/orion/main/pg-repl-password
systemctl enable --now orion-sentinel@main orion-keeper@main orion-proxy@main
```

The keepers wait until there is a cluster (`no cluster data available, waiting for it to appear`). Every keeper also
makes its own key, asks for a certificate for PostgreSQL, and waits with PostgreSQL until it has one. Sign the
requests from your workstation (with the CA keys of the bootstrap):

```bash
orion-cli pki sign --dry-run   # the requests, with the names of each keeper
orion-cli pki sign
```

The keepers keep the key and the certificates in `/var/lib/orion/<cluster>/keeper/tls`, and renew the certificate
before it expires: run `orion-cli pki sign` again then, or from a timer on the host with the CA keys (see
[PostgreSQL TLS](../operations/postgres-tls.md)).

## The cluster

From your workstation:

```bash
orion-cli init --wait     # a new cluster with the default settings; see Initialization for your own
orion-cli status
psql "host=10.0.0.11 port=25432 user=postgres dbname=postgres"
```

The sentinel picks a keeper to initialize the database, and makes the others standbys. See
[Initialization](../cluster/initialization.md) for a cluster with your own settings, and
[PostgreSQL parameters](../operations/postgres-parameters.md) to change them later, e.g.:

```bash
orion-cli update --patch --wait '{"pgParameters": {"work_mem": "8MB"}}'
```

## Running it

- **Logs:** `journalctl -u orion-keeper@main`, also for PostgreSQL (the keeper passes on its output).
- **Stopping a keeper** stops PostgreSQL with a fast shutdown: systemd only signals the keeper (`KillMode=mixed`), which
  stops PostgreSQL itself. When the keeper of the primary stops, the sentinel fails over after `failInterval` (20
  seconds by default). Move the primary first with `orion-cli failkeeper <keeper> --wait`, see
  [Failover and switchover](../operations/failover-switchover.md).
- **A new or restarted proxy** accepts connections after the sentinel has enabled it, which takes up to half a minute;
  until then it closes them. Restart the proxies one by one.
- **New certificates for the api:** `systemctl reload orion-api@main` (SIGHUP), see
  [Certificates](../api/certificates.md#running-the-api).
- **An upgrade of Orion:** replace the binaries, and restart the services host by host: the sentinels and the proxies,
  the keepers of the standbys, and then the keeper of the primary after moving the primary to an upgraded standby.
- **Monitoring:** set `ORIONKEEPER_METRICS_LISTEN_ADDRESS`, `ORIONSENTINEL_METRICS_LISTEN_ADDRESS` and
  `ORIONPROXY_METRICS_LISTEN_ADDRESS`, each with its own port on a host; the api serves `/metrics` on its probe port.
  See [Monitoring](../operations/monitoring.md).

## For ansible-role-orion

The role installs exactly these files. The settings it needs, with the defaults of this page:

| Setting | Default | Used for |
|---------|---------|----------|
| The release | | The download of the binaries to `/usr/local/bin` |
| The clusters | `main` | One instance of each unit per cluster, `/etc/orion/<cluster>/` |
| The etcd hosts | An inventory group | `ETCD_INITIAL_CLUSTER`, and the `*_STORE_ENDPOINTS` of all components |
| The database hosts | An inventory group | Which hosts run a keeper, a sentinel and a proxy |
| The api host | One host | Which host runs the api, and where `orion-cli bootstrap` connects to |
| `ORIONKEEPER_UID` | The short host name (`-` becomes `_`) | Unique per keeper |
| `ORIONKEEPER_PG_LISTEN_ADDRESS`, `ORIONPROXY_LISTEN_ADDRESS` | The default IPv4 address of the host | |
| `ORIONKEEPER_PG_PORT`, `ORIONPROXY_PORT` | `5432`, `25432` | Different per cluster on one host |
| `ORIONAPI_PORT`, `ORIONAPI_PROBE_PORT` | `8443`, `8080` | Different per cluster on one host |
| The passwords, the bootstrap secret | From a vault | `pg-su-password`, `pg-repl-password`, `bootstrap-secret` |
| The CA passphrase | From a vault | `ORIONCLI_CA_PASSPHRASE` for `orion-cli bootstrap` (on the control node, or a management host) |
| Extra settings per component | | Extra lines in the environment files |

The order of the role: etcd on all etcd hosts, the api, `orion-cli bootstrap` (once, when `/var/lib/orion/<cluster>/api`
is empty), the sentinels, keepers and proxies, `orion-cli pki sign` (for the keepers that asked for a certificate),
`orion-cli init` (once, when `orion-cli status` reports no cluster), then `orion-cli update` for the cluster spec. Restarts go host by host, as in [Running it](#running-it).
