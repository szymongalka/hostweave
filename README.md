<p align="center"><img src="logo.svg" alt="" width="88"></p>
<h1 align="center">Hostweave</h1>
<p align="center">One network for standalone <a href="https://linuxcontainers.org/incus/">Incus</a> hosts, wherever they are.</p>
<p align="center">
  <a href="https://github.com/szymongalka/hostweave/actions/workflows/ci.yml"><img src="https://github.com/szymongalka/hostweave/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/szymongalka/hostweave/releases/latest"><img src="https://img.shields.io/github/v/release/szymongalka/hostweave" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0--or--later-blue" alt="License"></a>
</p>
<p align="center">English · <a href="README.pl.md">Polski</a></p>

Hostweave connects a server in a data center, a machine at home and one in the office so that containers and virtual
machines on them talk to each other as if they were in one place. An instance gets an address that is unique in the whole
network and keeps it when you move it to another host.

![Dashboard of the web panel with four hosts](docs/images/dashboard.png)

## Features

- **Works behind NAT.** Only one host needs a public address. The others find a direct way to each other, also when both are behind NAT
  or their addresses change. Where that is impossible, traffic goes through another host.
- **No cluster and no central server.** Every host works on its own when the others are down, so there is no quorum to lose.
- **Addresses that move.** `hostweave move web fra` moves an instance with its data and address.
- **All hosts in one Incus web UI**, like a cluster, although each stays independent.
- **Access for people.** WireGuard profiles for laptops and phones, and groups that say what each user can reach.
- **Host firewall and shared ACLs**, the same on every host.
- **Safe changes.** A change to groups or the firewall reverts itself if you do not confirm it, so you cannot lock yourself out.
- **One binary**: agent, commands, text interface and an optional web panel, in English and Polish.

## Quick start

You need Debian 13 on x86_64 and one host with a public address. The installer adds the missing packages, including Incus.

**1. First host**, the one with a public address and open ports UDP 51820 and 51821:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh

It asks a few questions and prepares the network, a WireGuard profile for your computer and a certificate for the Incus web UI.

**2. Next hosts.** Create an invite and run the command it prints on the new host:

    sudo hostweave invite

**3. Instances.** Create them as usual, on the `net0` network, which is the default one on a new Incus:

    incus launch images:debian/13 web
    hostweave status
    hostweave move web home

`hostweave` without arguments opens the text interface, and `hostweave help` lists the commands.

> [!IMPORTANT]
> All hosts must be trusted: root on one of them means control over all. Read the [trust model](SECURITY.md#trust-model) first.

## How it works

```mermaid
flowchart LR
  subgraph home [Home, behind NAT]
    h[host] --- hi([backups])
  end
  subgraph dc [Data center, public address]
    w[host] --- wi([database])
  end
  subgraph office [Office, behind NAT]
    o[host] --- oi([git])
  end
  h <-->|WireGuard| w
  w <-->|WireGuard| o
  h <-->|WireGuard, direct| o
```

Every two hosts have an encrypted WireGuard tunnel. BIRD exchanges the routes to instances, one per instance, which is why an
address can move. The agent sets all this up and keeps the hosts in agreement, but carries no traffic itself:
when it stops or is being upgraded, the network keeps working. More in [Architecture](docs/architecture.md).

## Limits

- Hosts run Debian 13 on x86_64, with Incus 7.2 or newer.
- The network between instances is IPv4.
- Moving stops the instance for the time of the copy. There is no live migration and no shared storage.
- The panel is for a single administrator with full control over the network.

## Documentation

| | |
|---|---|
| [Installation](docs/installation.md) | requirements, hosts behind NAT, domain names, upgrade, removal, files |
| [Access and firewall](docs/access.md) | WireGuard clients, groups, certificates, firewall, ACLs |
| [Web panel](docs/panel.md) | turning on, login, all hosts in one web UI |
| [Architecture](docs/architecture.md) | how it works, addresses, ports, code |
| [Security](SECURITY.md) | trust model, reporting vulnerabilities |
| [Changelog](CHANGELOG.md) | what is new |

## Development

You need Go 1.27, Node.js 22 or newer and `make`:

    make          # panel and program, in dist/hostweave
    make test     # unit tests
    make lab      # four real hosts made of Incus containers: joining, NAT, moves, failures, upgrade

See [Contributing](CONTRIBUTING.md).

## License

GNU AGPL version 3 or later (`AGPL-3.0-or-later`), see [LICENSE](LICENSE).
Anyone who offers a modified version to others, also over a network, must give them its source code.

Hostweave is an independent project, not affiliated with the creators of Incus.
