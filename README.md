<img src="logo.svg" alt="" width="64">

# Hostweave

[Polski](README.pl.md)

Connects standalone Incus hosts into one network. Instances have addresses from a shared pool and keep them when moved.

- Hosts with a public address, behind NAT and behind CGNAT. Only the WireGuard ports need to be open to the internet.
- No Incus cluster and no central server. You keep managing instances in the Incus web UI.
- WireGuard clients with group-based access, host firewalls and shared ACLs.
- A change to groups or the firewall reverts itself if you do not confirm it.
- A single binary: agent, commands, TUI and an optional web panel.

## Quick start

You need Debian 13, Incus 7.2 or newer and the `bird2 wireguard-tools nftables` packages.

On the first host, with a public address:

    ./hostweave init --name waw --endpoint 203.0.113.5
    hostweave invite

On every other host:

    ./hostweave join TOKEN --name home

Plain `hostweave` opens the TUI. For the other commands run `hostweave help`.

All hosts must be trusted. Before you start, read the [trust model](SECURITY.md#trust-model).

## Documentation

- [Installation, upgrade and files](docs/installation.md)
- [Clients, groups and firewall](docs/access.md)
- [Web panel](docs/panel.md)
- [Architecture](docs/architecture.md)
- [Contributing](CONTRIBUTING.md) and [reporting vulnerabilities](SECURITY.md)

## Building

You need Go 1.27, Node.js 22 or newer and `make`:

    make

The binary is written to `dist/hostweave`.

## License

GNU AGPL version 3 or later (`AGPL-3.0-or-later`), see [LICENSE](LICENSE).
Anyone who offers a modified version to others, also over a network, must give them its source code.

Hostweave is an independent project, not affiliated with the creators of Incus.
