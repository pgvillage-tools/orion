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
- You define a **topology** through the api: replicated clusters (physical streaming replication), logical replication
  between them, bouncers and proxies. Orion creates it on the machines, keeps it alive, and changes it when you change
  the topology.
- Hard procedures become a change of the topology: a major upgrade with minimal downtime, moving traffic to another
  datacenter, a bouncer that follows the primary.
- On every machine runs **one binary and one service**, `orion`. It starts everything else (etcd, the api, keepers,
  sentinels, proxies) as **child processes**, each as its own user. The parent runs as root and does nothing but
  start those children.
- You install the packages on the machines, start `orion`, and bootstrap everything else through the api.

## The goal

Today an Orion cluster is one replicated cluster, set up by hand: you start etcd, the api, and a keeper, sentinel and
proxy per host. That is the MVP, and it stays a supported way to run Orion.

The goal is to manage machines instead of processes. The machines share one view of *what should be there*, in etcd.
Every machine runs the api, which is the interface to that view: there is no central server. When you change the view
through the api, the machines change what they run.

Some examples of what that makes possible:

- **Create a topology**, and the machines start the processes it needs, until everything runs as defined.
- **A major upgrade with minimal impact**: add a second replicated cluster on the new major version to the topology,
  fed from the first one by logical replication. Once it has caught up, move the traffic to it, and remove the old
  cluster from the topology.
- **Several datacenters**: replicated clusters in each datacenter, linked by logical replication (eventually
  consistent), with the traffic going to the datacenter that has the primary.
- **Bouncers and proxies** as part of the topology, or not, following the primary in the primary datacenter.

The topology is the abstraction that hides how each of these is done: the steps, their order, and what to do when one
fails. All setups that people build by hand today should be expressible as a topology.

## Concepts

| Concept | What it is |
|---------|------------|
| **Machine cluster** | The machines that run one Orion: one etcd, one api (on every machine), one view of what should be there. |
| **Node** | A machine in the machine cluster, with its locality (region, datacenter, room, rack, ...) and capacity (CPU, memory, disks). |
| **Topology** | What should run: replicated clusters, the logical replication between them, and the services in front of them. Defined through the api, stored in etcd. |
| **Replicated cluster** | A primary with its standbys (physical streaming replication): what an Orion cluster is today, with its keepers and sentinels. |
| **Logical link** | Logical replication from one replicated cluster to another (publications and subscriptions), e.g. for a major upgrade or between datacenters. |
| **Proxy service** | A proxy or bouncer that clients connect to, pointed at a replicated cluster, and movable to another one. |
| **Instance** | One process the topology needs on one node: a keeper, a sentinel, a proxy. Orion chooses its node, port and directories. |

## Components

```mermaid
flowchart TB
    subgraph node["Every node: one service, orion"]
        sup["orion (root)<br/>supervisor"]
        agent["agent (orion)"]
        api["api (orion)"]
        etcd["etcd (etcd)"]
        k["keeper c1 (postgres)"]
        s["sentinel c1 (orion)"]
        p["proxy (orion)"]
        sup --> agent & api & etcd & k & s & p
        agent -. "start / stop" .-> sup
    end
    agent <--> etcd
    api <--> etcd
    ctrl["controller<br/>(in the api, one leader)"] <--> etcd
```

### The supervisor (root)

The `orion` process that systemd starts. It is the only part that runs as root, so it does as little as possible:

- It starts, watches and restarts its children, each **as its own user**: etcd as `etcd`, keepers as `postgres`, the
  api, the agent, sentinels and proxies as `orion`.
- It does what needs root: creating the directories of a child with the right owner (data directories,
  `/run/postgresql`), and setting its limits: I/O priority (etcd, see
  [etcd next to PostgreSQL](../deploy/store.md#etcd-next-to-postgresql)), memory and CPU (cgroups), OOM score.
- It has **no network and no etcd**. It takes orders only from the agent, over a local socket, from a fixed list: which
  components exist, as which user each runs, below which directories its data may live. A compromised agent can ask
  "start keeper X"; it can't make the supervisor run anything else as root.

This is privilege separation, as in OpenSSH and Postfix.

### The agent (one per node)

Unprivileged. It registers its node (locality, capacity), watches etcd for the instances assigned to its node, and
asks the supervisor to start and stop them. It chooses what only the node knows: a free port, the directories on the
right disk. Before it stops a keeper that runs the primary, it switches over first.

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

1. Install the packages (PostgreSQL, `orion`) on the machines, and start the `orion` service on all of them.
2. The supervisor starts the agent and the api. Without certificates, the api starts in
   [bootstrap mode](../api/bootstrap-design.md).
3. `orion-cli bootstrap` against the first node: the PKI, and a one-member etcd.
4. `orion-cli bootstrap --join` against every other node (#327): each gets its certificates (the cli signs its
   requests) and joins etcd.
5. From then on, everything goes through the api: define a topology, and the nodes start what it needs.

### Changing a topology

The controller compares the topology with what runs, and plans the difference. Simple changes (one more standby, a
proxy on another node) are placed and started. Changes that need steps in order (a new major version, moving traffic
to another datacenter) become an **operation**: a list of steps with their state in etcd, which you can follow
through the api, and which continues after a failover of the controller.

## Kubernetes

Kubernetes (v3) already has nodes, placement and a supervisor (the kubelet). There, an operator maps the same
topology onto Kubernetes resources, instead of the supervisor and the agent. The topology api is the same in both.

## What stays from the MVP

- The keeper, the sentinel and the proxy keep working as they do: the agent starts them with the settings it chose.
- The MVP setup (separate services, external etcd, see [Orion with systemd](../deploy/systemd.md)) stays supported, for
  people who want to run the parts themselves.

## Phases

| Phase | What | Issues |
|-------|------|--------|
| **MVP** | Stolon-like setup with the api, TLS, docs, systemd and compose. | milestone MVP |
| **v1a: the platform** | The `orion` binary and service: supervisor, agent, embedded etcd, bootstrap and join through the api, nodes with locality and capacity. | #342 #343 #344 #345 #346 #348 #349 #376 #474 |
| **v1b: topologies** | The topology api, the controller and placement: replicated clusters, standby clusters, proxy services that can move. | #350 #351 #352 #353 #354 #355 |
| **v1c: operations** | Logical links between replicated clusters, the major-upgrade operation, moving traffic between datacenters. | to be created |

## Open questions

- **The protocol between the agent and the supervisor**: the exact list of commands, and how the supervisor checks
  them.
- **When the supervisor stops or crashes**: children that keep running and are taken over by the next supervisor
  (PostgreSQL keeps running), or a stop of everything with a switchover first.
- **The topology api**: its resources and how much of a change is declarative versus an explicit operation (moving
  traffic is a decision, not only a difference).
- **Placement**: the rules (spread over failure domains, capacity, keeping instances where they are) and what happens
  when a node is gone.
