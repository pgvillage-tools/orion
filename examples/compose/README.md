# Orion with docker compose

An Orion cluster in containers, for testing: etcd, two sentinels, three keepers, a proxy and the api, bootstrapped
with `orion-cli`.

```bash
cp example.env .env                                   # and change the secrets in it
docker compose up -d
docker compose run --rm cli bootstrap --api-san api   # once: the certificates
docker compose run --rm cli pki sign                  # the certificates of PostgreSQL
docker compose run --rm cli init --wait               # once: the cluster
docker compose run --rm cli status
psql "host=127.0.0.1 port=25432 user=postgres dbname=postgres"
```

See [Orion with docker compose](../../docs/deploy/compose.md)
([online](https://pgvillage-tools.github.io/orion/deploy/compose/)) for the settings and the other commands.
