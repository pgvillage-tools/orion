---
title: Orion platform design
summary: Where Orion is going after the MVP - a PostgreSQL cluster manager that creates and changes whole topologies through its api
authors:
  - Sebas Mannem
date: 2026-12-11
---

# Orion platform design

!!! note "Design, not documentation of what exists"

    This page describes where Orion is going after the MVP. Nothing on it exists yet, apart from the parts it builds
    on: the api, the [bootstrap](../api/bootstrap-design.md), the keeper, the sentinel and the proxy. See
    [Phases](#phases) for the order.

## TL;DR

- Orion becomes a **PostgreSQL cluster manager**: a set of machines (three VMs, ten physical servers, or a rack sold
  as an appliance) that together run whatever PostgreSQL setups you define.
- You define a **topology** through the api: replicasets (physical streaming replication), streams between them
  (a standby cluster, logical replication, ...), and proxies or bouncers in front of them. Orion creates it on the machines, keeps it alive, and changes it when you change
  the topology.
- Hard procedures become a change of the topology: a major upgrade with minimal downtime, moving traffic to another
  datacenter, a bouncer that follows the primary.
- On every machine runs **one binary and one service**, `orion`. It starts everything else (etcd, the api, keepers,
  sentinels, proxies) as **child processes**, each as its own user. The parent runs as root, listens on no port, and
  only starts what it reads from etcd, checked against a fixed list.
- You install the packages on the machines, start `orion`, and bootstrap everything else through the api.

## The goal

Today an Orion cluster is one replicaset, set up by hand: you start etcd, the api, and a keeper, sentinel and
proxy per host. That is the MVP, and it stays a supported way to run Orion.

The goal is to manage machines instead of processes. The machines share one view of *what should be there*, in etcd.
Every machine runs the api, which is the interface to that view: there is no central server. When you change the view
through the api, the machines change what they run.

Some examples of what that makes possible:

- **Create a topology**, and the machines start the processes it needs, until everything runs as defined.
- **A major upgrade with minimal impact**: add a second replicaset on the new major version to the topology, fed
  from the first one by a logical stream. Once it has caught up, move the traffic to it, and remove the old replicaset
  from the topology.
- **Several datacenters**: replicasets in each datacenter, linked by logical streams (eventually consistent), with the traffic going to the datacenter that has the primary.
- **Bouncers and proxies** as part of the topology, or not, following the primary in the primary datacenter.

The topology is the abstraction that hides how each of these is done: the steps, their order, and what to do when one
fails. All setups that people build by hand today should be expressible as a topology.

## Resources

The resources come from an earlier design of a v2 api (`api/v2` on the branch `feature/v2_api`):

```text
Cluster          the servers that run one Orion, reachable through its apis
├─ APIs          the api instances of the cluster
├─ Nodes         the servers: hardware, VMs or pods
├─ Stores        the consensus stores (etcd) that hold the state of the cluster
└─ Topologies
   └─ Topology       a logical unit of PostgreSQL instances
      ├─ Replicasets     physical replication: a primary and its standbys
      │  ├─ Keepers        one PostgreSQL instance each
      │  └─ Sentinels      decide on a new primary
      ├─ Streams         replication between two replicasets
      └─ Proxies         where clients connect: the primary of the primary replicaset
```

| Resource | What it is |
|----------|------------|
| **Cluster** | The servers that run one Orion, with one view of what should be there. Every node runs the api. Not the same as the cluster of the v1 api, which is one replicaset (see below). |
| **API** | An api instance of the cluster, on every node. |
| **Node** | A server in the cluster (hardware, a VM or a pod), with its locality (region, datacenter, room, rack, ...) and capacity (CPU, memory, disks). |
| **Store** | A consensus store (etcd) that holds the state of the cluster. One to start with; the list leaves room for more. |
| **Topology** | What should run: replicasets, the streams between them, and the proxies in front of them. Defined through the api, stored in etcd. |
| **Replicaset** | A primary with its standbys (physical streaming replication), with its keepers and sentinels: what an Orion cluster is today. Which instance is primary isn't fixed: it changes with a failover or switchover. |
| **Keeper** | One PostgreSQL instance of a replicaset, with the keeper that manages it. |
| **Sentinel** | Watches a replicaset and decides on a new primary when the primary fails or is demoted. |
| **Stream** | Replication from one replicaset (the source) to another (the destination), of a type: **physical** (a standby cluster), **logical** (publications and subscriptions, e.g. for a major upgrade or between datacenters), **BDR** (bidirectional), or **Kafka** (out of PostgreSQL). |
| **Proxy** | Where clients connect: a proxy or bouncer that points at the primary of the primary replicaset of its topology, and moves along when that changes. |

Every keeper, sentinel and proxy is an **instance**: one process on one node. Orion chooses its node, port and
directories.

**Names in the v1 and v2 api.** In the v1 api (`/v1/cluster`), a cluster is one replicaset. The v2 api uses the names
above, where the cluster is all servers. The v1 api stays as it is, for the MVP setup.

The tree above is what the api shows (the status of each resource). The resources you create and change (their spec)
are designed together with the topology api (v1b).

## Components

```mermaid
flowchart TB
    subgraph node["Every node: one service, orion"]
        sup["orion (root)<br/>supervisor"]
        api["api (orion)"]
        etcd["etcd (etcd)"]
        k["keeper c1 (postgres)"]
        s["sentinel c1 (orion)"]
        p["proxy (orion)"]
        sup --> api & etcd & k & s & p
    end
    sup -- "reads what runs on its node" --> etcd
    api <--> etcd
    ctrl["controller<br/>(in the api, one leader)"] <--> etcd
```

### The supervisor (root)

The `orion` process that systemd starts. It is the only part that runs as root, so it does as little as possible:

- It reads from etcd which instances should run on its node, and starts, watches and restarts them, each **as its
  own user**: etcd as `etcd`, keepers as `postgres`, the api, sentinels and proxies as `orion`.
- It checks every instance against a **fixed list**: which components exist, as which user each runs, below which
  directories its data may live, and rules like "never initialize over an existing data directory" and "never delete
  data". Whatever is in etcd, it can't make root run anything else.
- It does what needs root: creating the directories of a child with the right owner (data directories,
  `/run/postgresql`), and setting its limits: I/O priority (etcd, see
  [etcd next to PostgreSQL](../deploy/store.md#etcd-next-to-postgresql)), memory and CPU (cgroups), OOM score.
- It listens on no port. It connects to etcd as a client, with a certificate of its own.
- It registers its node (locality, capacity), chooses what only the node knows (a free port, the directories on the
  right disk), and before it stops a keeper that runs the primary, it asks for a switchover first.
- It watches the certificate files of its children, and has a child reload them when they change (PostgreSQL needs
  a reload for a renewed server certificate), or restarts it when it can't reload.
- It sets up etcd at the bootstrap, from files the api writes (see [Bootstrap](#bootstrap)), and once etcd runs, it
  ignores those files.

### The api (on every node)

Stateless: the state is in etcd, so every node answers, and clients can use any of them (or a load balancer). It is
the api of today, extended with nodes, topologies and operations. It keeps the TLS model of the
[bootstrap design](../api/bootstrap-design.md): mTLS, and the CA keys only with the cli.

### The controller (one leader)

Runs in the api, but only on the node that won the election in etcd, like the sentinel today. It turns topologies
into instances on nodes (placement, by locality and capacity), and runs the **operations**: multi-step changes like a
major upgrade. An operation keeps its progress in etcd, so a new leader continues where the old one stopped.

### etcd

A child process like the others, not part of the `orion` process: its I/O priority and limits only work per process,
and a pause or crash of another part must not stall it. The first node starts a one-member etcd; the next nodes join
as learners and become voters by failure domain (#474).

### Why no agent between root and etcd

An unprivileged agent that reads etcd and passes orders to root (privilege separation, as in OpenSSH) adds little
here: the protection is root's fixed list, not who passes the orders on. Whoever can write to etcd could pass any
order through an agent too, and Go's memory safety makes an exploit of the etcd client in root far less likely than
the C bugs that OpenSSH guards against.

### Why child processes, and not goroutines

Everything is Go, so it could all run in one process. It doesn't, because:

- **A panic kills the whole process.** In one process, a bug in a sentinel would take down etcd, the api and every
  keeper on the node at once; the same bug on three nodes takes down etcd's majority. As child processes, one
  instance restarts.
- **Limits are per process**: I/O priority for etcd, memory and CPU per keeper, the OOM score.
- **Users are per process**: PostgreSQL refuses to run as root, and etcd and the api shouldn't run as `postgres`.
- **Upgrading Orion**: the supervisor can replace its children one by one (sentinels and proxies, then each keeper
  after a switchover) instead of restarting everything on the node at once.

It is still one binary and one service: the children are the same `orion` binary in another mode (`orion etcd`,
`orion keeper ...`).

## Lifecycle

### Bootstrap

Before the bootstrap there is no etcd for root to read. So the bootstrap goes through files: the api writes them,
root reads them once, and sets up etcd.

**The first node**

1. Install the packages (PostgreSQL, `orion`) on the machines, and start the `orion` service on all of them. Without
   etcd, root only starts the api, which starts in [bootstrap mode](../api/bootstrap-design.md).
2. `orion-cli bootstrap` against the first node. Besides the certificates of the api, the cli signs the certificates
   of the node's etcd member and of root's etcd client, and a **member statement**: a small JSON file saying "start a
   new etcd cluster", with the cluster ID and this member's name and addresses, signed by the cli.
3. The api writes the certificates and, last, the member statement into the node's bootstrap directory.
4. Root sees the member statement, checks it (see [Threat model](#threat-model)), sets up etcd's directories and
   starts etcd. From then on it reads from etcd what should run on its node.
5. The api waits until etcd is healthy, and claims the PKI in it (#327).

**Every next node**

1. Root starts the api in bootstrap mode, as on the first node.
2. `orion-cli bootstrap --join` against the new node (#327). The cli adds the node to etcd as a learner, through an
   api that already runs, and signs the node's certificates and a member statement saying "join", with the cluster
   ID and the list of members.
3. The api writes them; root checks them, checks the members it should join, and starts etcd, which joins.
4. The controller promotes the learner to a voter by failure domain (#474).

After that, everything goes through the api: define a topology, the controller writes which instances run on which
node, and root on each node starts them.

### Changing a topology

The controller compares the topology with what runs, and plans the difference. Simple changes (one more standby, a
proxy on another node) are placed and started. Changes that need steps in order (a new major version, moving traffic
to another datacenter) become an **operation**: a list of steps with their state in etcd, which you can follow
through the api, and which continues after a failover of the controller.

## Threat model

The api is the part that is exposed the most. What a compromised api can and can't do:

- **It can't make root set up a wrong etcd.** Root only accepts a member statement and etcd certificates that are
  signed by the cli and chain to the **pinned root**: the root CA certificate root saved at the first bootstrap (or
  that was put there beforehand, e.g. by Ansible), in a file only root can write. The api has no CA keys, so it can't
  sign a statement saying "start a new cluster" on a node that should join (two etcd clusters, two views of what
  should be there), or "join these members" pointing at an etcd of the attacker.
- **Before it joins, root checks the members**: their server certificates must chain to the pinned root, and the
  cluster ID must be the one in the statement.
- **Root uses the bootstrap files only once.** Once etcd runs, root ignores them: whatever the api writes there has no
  effect. Changing the etcd membership of a node after that takes an operator on the host.
- **It can't touch the data directly**: etcd's data directory belongs to `etcd`, PostgreSQL's to `postgres`, both mode
  `0700`; the api runs as `orion`.
- **It can misuse the permissions the api has**: it can write desired state to etcd, so it can disturb the clusters.
  Every part can misuse its own permissions once it is compromised. Root's fixed list limits that: no commands as
  root, no initialization over existing data, no deleting data.
- **Later: only the real part can use its client certificate.** Each part's key readable only by its user, short-lived
  certificates, and possibly keys bound to the hardware (TPM), so a stolen key is of little use elsewhere.

## Kubernetes

Kubernetes (v3) already has nodes, placement and a supervisor (the kubelet). There, an operator maps the same
topology onto Kubernetes resources, instead of the supervisor. The topology api is the same in both.

## What stays from the MVP

- The keeper, the sentinel and the proxy keep working as they do: root starts them with the settings it chose.
- The MVP setup (separate services, external etcd, see [Orion with systemd](../deploy/systemd.md)) stays supported, for
  people who want to run the parts themselves.

## Phases

| Phase | What | Issues |
|-------|------|--------|
| **MVP** | Stolon-like setup with the api, TLS, docs, systemd and compose. | milestone MVP |
| **v1a: the platform** | The `orion` binary and service: the root supervisor, embedded etcd, bootstrap and join through the api (signed member statements), nodes with locality and capacity. | #342 #343 #344 #345 #346 #348 #349 #376 #474 |
| **v1b: topologies** | The topology api, the controller and placement: replicasets, physical streams (standby clusters), proxies that move along. | #350 #351 #352 #353 #354 #355 |
| **v1c: operations** | Logical streams between replicasets (later BDR and Kafka), the major-upgrade operation, moving traffic between datacenters. | to be created |

## Open questions

- **The fixed list of root**: the components, users and directories, and the rules it enforces; the format of the
  member statement.
- **When the supervisor stops or crashes**: children that keep running and are taken over by the next supervisor
  (PostgreSQL keeps running), or a stop of everything with a switchover first.
- **The topology api**: its resources and how much of a change is declarative versus an explicit operation (moving
  traffic is a decision, not only a difference).
- **Placement**: the rules (spread over failure domains, capacity, keeping instances where they are) and what happens
  when a node is gone.
- **Client certificates that only the real part can use** (see [Threat model](#threat-model)).
