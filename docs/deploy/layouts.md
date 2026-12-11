---
title: Deployment layouts
summary: Where to run the components on two or more hosts, and how clients reach the primary with a load balancer or a virtual IP
authors:
  - Sebas Mannem
date: 2026-11-29
---

# Deployment layouts

This page shows how to place the components on two or more hosts (bare metal or VMs). On Kubernetes, see
[Kubernetes](k8s.md); to try Orion on one host, see [Getting started](getting-started.md). For the services on
these hosts, see [Orion with systemd](systemd.md).

## Where the store runs

The store (etcd) can run on the PostgreSQL hosts or on hosts of its own:

- etcd needs a majority of its members, so at least three members to survive the loss of one, each in its own failure
  domain. With two PostgreSQL hosts, the third member needs a host of its own anyway.
- On the PostgreSQL hosts, give etcd a disk of its own, or at least a higher I/O priority: see
  [etcd next to PostgreSQL](store.md#etcd-next-to-postgresql).
- Hosts of its own make sense when several Orion clusters share one store (see
  [The store](store.md#several-clusters-in-one-store)).

## One keeper, sentinel and proxy per host

Every PostgreSQL host runs a keeper, a sentinel and a proxy. Two hosts are enough for a primary and a standby; add
hosts for more standbys. The sentinels don't need a majority: they elect a leader in the store, so two are enough.

Clients connect to the proxies, never to the instances directly: a proxy only forwards to the primary the sentinel
elected, and closes connections to an old primary (see [FAQ](../faq.md#why-should-clients-connect-through-the-proxy)).
Start the proxies with a `--listen-address` the clients can reach (the default is `127.0.0.1`).

The api runs once, on one of the hosts or elsewhere. The cluster keeps running without it (see
[FAQ](../faq.md#does-the-cluster-need-the-api-to-keep-running)).

## With a load balancer

```mermaid
flowchart TB
    client([clients]) --> lb[load balancer]
    lb --> proxyA & proxyB
    subgraph A[host A]
        proxyA[proxy] ~~~ sentinelA[sentinel] ~~~ keeperA[keeper + PostgreSQL]
    end
    subgraph B[host B]
        proxyB[proxy] ~~~ sentinelB[sentinel] ~~~ keeperB[keeper + PostgreSQL]
    end
    A & B --> store[(etcd, 3 hosts)]
```

The load balancer spreads the connections over the proxies, and clients connect to the address of the load balancer.
Use a TCP health check on the proxy port: a proxy that can't reach the store stops listening (with `--stop-listening`,
the default), so the load balancer stops sending connections to it. Every proxy forwards to the same primary, so it
doesn't matter which one a client gets.

## With a virtual IP

```mermaid
flowchart TB
    client([clients]) --> vip{{virtual IP}}
    vip --> proxyA
    vip -.-> proxyB
    subgraph A[host A]
        proxyA[proxy] ~~~ kaA[keepalived] ~~~ keeperA[keeper + PostgreSQL + sentinel]
    end
    subgraph B[host B]
        proxyB[proxy] ~~~ kaB[keepalived] ~~~ keeperB[keeper + PostgreSQL + sentinel]
    end
    A & B --> store[(etcd, 3 hosts)]
```

Every host also runs [keepalived](https://www.keepalived.org/), which keeps a virtual IP on one of the hosts, and moves
it when that host dies or can't be reached. Clients connect to the virtual IP. Give keepalived a check on the local
proxy port, so the IP also moves away from a proxy that stopped listening.

The virtual IP doesn't need to be on the host of the primary: the proxy on any host forwards to the primary.

## TLS

With TLS, clients verify the name of the load balancer or the virtual IP, not of the hosts. See
[PostgreSQL TLS](../operations/postgres-tls.md#which-names-the-certificate-needs).
