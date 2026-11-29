# orion - PostgreSQL cluster manager

![Orion Logo](logos/orion-color.png)

Orion is a cluster manager for PostgreSQL cluster toplogies. 
It is cloud native because by nature (Loosely Coupled, Microservice oriented, scalable, resilient, observable, etc.).
You can run Orion on Virtual Machines, and K8s environemts.

## Features

* Leverages PostgreSQL physicl and logical streaming replication.
* Resilient to any kind of partitioning. While trying to keep the maximum availability, it prefers consistency over availability.
* [kubernetes integration](examples/kubernetes/README.md) letting you achieve postgreSQL high availability.
* Uses a cluster store like [etcd](https://etcd.io) (v3 api) or the kubernetes API server as an high available data store and for leader election
* Asynchronous (default) and [synchronous](docs/operations/sync-replication.md) replication.
* Full cluster setup in minutes.
* Easy [cluster administration](docs/deploy/getting-started.md) with the api nd cli.
* Can do point in time recovery integrating with your preferred backup/restore tool.
* [Standby cluster](docs/operations/standby-cluster.md) (for multi site replication and near zero downtime migration).
* Automatic service discovery and dynamic reconfiguration (handles postgres and orion processes changing their addresses).
* Can use [pg_rewind](docs/operations/pg-rewind.md) for fast instance resynchronization with current master.

## Architecture

Orion is composed of the following main components

* keeper: it manages a PostgreSQL instance converging to the clusterview computed by the leader sentinel.
* sentinel: it discovers and monitors keepers and proxies and computes the optimal clusterview.
* proxy: the client's access point. It enforce connections to the right PostgreSQL master and forcibly closes connections to old masters.
* api: Manage Orion clusters with a restful API
* cli: consume the api in an easy way

For more details and requirements see [Orion Architecture and Requirements](docs/architecture.md)

<!-- Same diagram as docs/architecture.md: change both -->
```mermaid
flowchart LR
    clients([Clients])
    cli([orion-cli])
    proxy[orion-proxy]
    api[orion-api]
    sentinel["orion-sentinel<br/>(several, one leader)"]
    store[("store<br/>etcd v3 or Kubernetes api server")]

    subgraph node1 [Primary]
        keeper1[orion-keeper]
        primary[(PostgreSQL)]
    end
    subgraph node2 [Standby]
        keeper2[orion-keeper]
        standby[(PostgreSQL)]
    end

    clients -->|PostgreSQL protocol| proxy
    proxy -->|forwards to the primary| primary
    standby -->|streaming replication| primary
    keeper1 -->|manages| primary
    keeper2 -->|manages| standby
    cli -->|REST over mTLS| api

    keeper1 & keeper2 -->|own state; reads cluster data| store
    sentinel -->|leader election; reads states; writes cluster data| store
    proxy -->|own state; reads cluster data| store
    api -->|reads and changes cluster data; reads leader| store
```

## Documentation

The documentation is published at <https://pgvillage-tools.github.io/orion>, and its sources are in [docs](docs/index.md).

## Installation

## Quick start and examples

* [Getting started](docs/deploy/getting-started.md)
* [Docker compose example](docs/deploy/compose.md)
* [Kubernetes example](docs/deploy/k8s.md)
* [Two (or more) nodes setup](docs/deploy/layouts.md)

## Project Status

Orion is under active development and used in different environments. Probably its on disk format (store hierarchy and key contents) will change in future to support new features. If a breaking change is needed it'll be documented in the release notes and an upgrade path will be provided.

Anyway it's quite easy to reset a cluster from scratch keeping the current master instance working and without losing any data.

## Requirements

* PostgreSQL 14 to 18
* etcd (v3 api) or Kubernetes, depending on the store you use

* OS: currently orion is tested on GNU/Linux (with reports of people using it also on Solaris, *BSD and Darwin)

## build

To build orion we usually test and support the latest two major versions of Go like in the [Go release policy](https://golang.org/doc/devel/release.html#policy).

```
make
```

## High availability

Orion tries to be resilient to any partitioning problem. The cluster view is computed by the leader sentinel and is useful to avoid data loss (one example over all avoid that old dead masters coming back are elected as the new master).

There can be tons of different partitioning cases. The primary ones are covered by the [end-to-end tests](tests/README.md): crashed, frozen and wiped primaries, a store that is away, synchronous replication, and on Kubernetes deleted and hanging pods.

## FAQ

See the [FAQ](docs/faq.md). If you have additional questions please ask.

## Contributing to orion

orion is an open source project under the Apache 2.0 license, and contributions are gladly welcomed!
To submit your changes please open a pull request.

## Contacts

* For bugs and feature requests file an [issue](https://github.com/pgvillage-tools/orion/issues/new/choose)
