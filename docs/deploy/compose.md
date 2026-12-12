---
title: Orion with docker compose
summary: Run an Orion cluster with docker compose, from examples/compose, bootstrapped with orion-cli
authors:
  - Sebas Mannem
date: 2026-11-29
---

# Orion with docker compose

[`examples/compose`](https://github.com/pgvillage-tools/orion/tree/main/examples/compose) runs an Orion cluster with
one command: etcd, two sentinels, three keepers, a proxy and the api, from the release images. It is
[Getting started](getting-started.md) as a compose file, with the api in bootstrap mode, so the cli gets its
certificates from the api, and `orion-cli` as a service, so you don't need it on your machine.

CI runs this example with the images of every change (the `compose` suite in `tests/`), with the commands of this
page.

It is a test setup: the passwords are in a file next to the compose file, and the api and PostgreSQL only listen on
`127.0.0.1`. For a real deployment, see [Orion with systemd](systemd.md) and [Orion on Kubernetes](k8s.md).

## What you need

- **docker compose**, or **podman compose** (replace `docker compose` with `podman compose` below).
- **`psql`**, to connect to PostgreSQL (optional).
- The files `compose.yaml` and `example.env` from `examples/compose`, e.g. from a clone of the repository.

## The settings

docker compose reads the settings from `.env`, next to `compose.yaml`. Copy the example, and change the secrets:

```bash
cd examples/compose
cp example.env .env
```

| Setting | What it is |
|---------|------------|
| `ORION_TAG` | The release of the api, cli, sentinel and proxy images, e.g. `v0.3.0` (default `latest`). |
| `ORION_KEEPER_TAG` | The keeper image: the PostgreSQL major version, optionally with the release, e.g. `18-v0.3.0` (default `18`). |
| `ORION_BOOTSTRAP_SECRET` | The secret of the bootstrap: the api and `orion-cli bootstrap` must have the same one. |
| `ORION_CA_PASSPHRASE` | Encrypts the private keys of the CA, which the cli keeps; at least 8 characters. |
| `ORION_PG_SU_PASSWORD` | The password of the PostgreSQL superuser `postgres`. |
| `ORION_PG_REPL_PASSWORD` | The password of the replication user `repluser`. |

The compose file refuses to start without the secrets. `.env` is in `.gitignore`: don't commit it.

## Start the cluster

```bash
docker compose up -d
```

This starts etcd, the api, two sentinels, three keepers (`keeper0`, `keeper1` and `keeper2`) and the proxy. The
components wait for etcd to be healthy. The keepers wait until there is a cluster, and the api starts in bootstrap
mode: it has no certificates yet.

## Bootstrap the api

The `cli` service runs `orion-cli`, connected to the api on the compose network (`ORIONCLI_HOST=api`). It isn't
started by `docker compose up`: run it for each command, with `docker compose run --rm cli <command>`.

```bash
docker compose run --rm cli bootstrap --api-san api
# The api proved that it has the bootstrap secret
# Stored the certificates and the CA keys in /root/.orion/cli
# The api is in normal mode and deleted the CA keys: the bootstrap is done
```

- **The secret** proves to the cli that it talks to the right api, which gives the cli the CA, its client certificate
  and the private keys of the CA. The api keeps its own certificates, and no CA keys.
- **`--api-san api`** puts the name of the api on the compose network on the api certificate, next to `localhost` and
  `127.0.0.1`.
- **The cli keeps its files** in the volume `cli-home`, with the private keys of the CA encrypted with
  `ORION_CA_PASSPHRASE`. The api keeps its certificates in the volume `api-pki`.

See [Bootstrap design](../api/bootstrap-design.md) for how the bootstrap works, and
[API certificates](../api/certificates.md) to renew the certificates later.

## Sign the certificates of PostgreSQL

Every keeper makes its own key and asks for a certificate for PostgreSQL as soon as it starts, and waits with
PostgreSQL until it has one. Sign the requests with the CA of the cli:

```bash
docker compose run --rm cli pki sign --dry-run   # the requests, with the names of each keeper
docker compose run --rm cli pki sign
# Signed the certificate of keeper keeper0: valid until 2027-12-12T10:05:00Z (serial 4d2e…)
# ...
```

The keepers renew their certificates before they expire, and ask again for a new name: run `pki sign` again then. See
[PostgreSQL TLS](../operations/postgres-tls.md).

## Create the cluster

```bash
docker compose run --rm cli init --wait
# the cluster applied the change
docker compose run --rm cli status
```

The sentinels pick a keeper for the primary, and make the other two its standbys. `status` shows the sentinels (one is
the leader), the proxy, the keepers, and the tree with `(master)` behind the primary. See
[Initialization](../cluster/initialization.md) for a cluster with your own settings.

## Connect to PostgreSQL

The proxy listens on `127.0.0.1:25432`, and always forwards to the primary:

```bash
psql "host=127.0.0.1 port=25432 user=postgres dbname=postgres"   # the password: ORION_PG_SU_PASSWORD
```

## Fail over

```bash
docker compose run --rm cli failkeeper <primary> --wait   # the keeper that `status` shows as Master Keeper
docker compose stop <primary>                             # or stop the container of the primary
```

`failkeeper` moves the primary to a standby. When you stop the primary, the sentinels elect a standby after
`failInterval` (20 seconds by default); start it again with `docker compose start <primary>`, and it rejoins as a
standby. See [Failover and switchover](../operations/failover-switchover.md).

## Other commands

Every command of `orion-cli` works the same way, e.g.:

```bash
docker compose run --rm cli spec
docker compose run --rm cli update --patch --wait '{"pgParameters": {"work_mem": "8MB"}}'
```

The api listens on `127.0.0.1:8443` too, and its probes on `127.0.0.1:8080` (`/livez`, `/readyz`, `/status` and
`/metrics`, see [Monitoring](../operations/monitoring.md)).

To use an `orion-cli` on your machine instead of the `cli` service, bootstrap with it instead of with the service:
`ORIONCLI_BOOTSTRAP_SECRET=<the secret> orion-cli bootstrap`, before anything else. It connects to `127.0.0.1:8443`
by default, and keeps its files in `~/.orion/cli`. Only one cli gets the CA: the api leaves bootstrap mode after the
first bootstrap.

## Stop and clean up

```bash
docker compose down        # stops the cluster; the data, the certificates and the cluster stay in the volumes
docker compose up -d       # starts it again: no new bootstrap or init
docker compose --profile cli down -v   # removes the volumes too: the data, the certificates and the cli files
```

`--profile cli` is needed for the volume of the cli (its certificate and the CA keys): without it, `down -v` keeps that
volume, and the next `bootstrap` refuses to overwrite its files.

After `down -v`, start again from [Start the cluster](#start-the-cluster): the api is in bootstrap mode again, with a
new CA.

## How the compose file is set up

- **The components** are configured with environment variables, like in [Getting started](getting-started.md) and on
  [Managing keepers](../operations/keepers.md#with-environment-variables): `*_STORE_ENDPOINTS=http://etcd:2379`
  for all, and `ORIONKEEPER_UID` and `ORIONKEEPER_PG_LISTEN_ADDRESS` (the name of its service) per keeper. The images
  set the rest (cluster `orion`, store `etcdv3`).
- **Every keeper has two volumes:** `/pgdata` (the data directory) and `/pgwal` (the WAL).
- **The passwords are environment variables** of the keepers. For a real deployment, use password files
  (`ORIONKEEPER_PG_SU_PASSWORDFILE` and `ORIONKEEPER_PG_REPL_PASSWORDFILE`).
- **etcd** is a single member without TLS, with its data in the volume `etcd-data`. See [The store](store.md) for a
  real store.
- **All containers restart** unless you stop them (`restart: unless-stopped`).
