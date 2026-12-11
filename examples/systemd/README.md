# Orion with systemd

systemd units and settings for etcd and, per cluster, the Orion keeper, sentinel, proxy and api: the reference for
`ansible-role-orion`.

| File | Install as |
|------|------------|
| `etcd.service` | `/etc/systemd/system/etcd.service` |
| `orion-{keeper,sentinel,proxy,api}@.service` | `/etc/systemd/system/` (one instance per cluster: `orion-keeper@<cluster>`) |
| `env/etcd.env` | `/etc/orion/etcd.env` |
| `env/{keeper,sentinel,proxy,api}.env` | `/etc/orion/<cluster>/` |

See [Orion with systemd](../../docs/deploy/systemd.md)
([online](https://pgvillage-tools.github.io/orion/latest/deploy/systemd/)) for the users, the secrets, the order and
the bootstrap.
