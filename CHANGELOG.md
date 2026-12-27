# Changelog

Versions are numbered by year, month and patch, for example `26.12.1`. Pre-releases end with `-rc.1`.

## Unreleased

- Hosts behind NAT connect directly more often. Those behind the same router use their local addresses, and those behind different
  routers find each other again after one of the addresses changes, usually within a minute.
- A public host can have a domain name instead of an address: `hostweave endpoint home.example.com`. Its address is checked regularly.
  All hosts need this version first.
- An error in the part that looks after Incus, or in the view of all hosts, no longer stops the agent. It is shown in `hostweave status`.

## 26.12.5

- A new instance keeps the address it got from DHCP also when it starts right after being created. Before, it often got
  another one assigned and other hosts could not reach it until a restart.
- The agent no longer changes an instance that has not got an address yet, which could block its first start.
- Instances can be moved to a host that left the network and joined it again.

## 26.12.4

- The panel shows the instances of all hosts together in the Incus web UI, at `/ui/`, as if the hosts were a cluster.
  They stay independent, see [Web panel](docs/panel.md#remote-incus).
  A host that was offline catches up on the changes of shared profiles, networks and other settings.

## 26.12.3

- `hostweave setup` guides through the first host: the network, a storage pool, a WireGuard profile, a certificate and the panel.
  The installer starts it when run without arguments.
- Certificates for the Incus web UI, managed for all hosts at once in `hostweave cert`, the TUI and the panel. They also open the panel.

## 26.12.2

- The agent starts BIRD again when it stops, and reports an error when that fails.
- A failed network restart during `upgrade` no longer leaves the host without the agent.
- `upgrade` and `leave` refuse to interrupt moving an instance.
- An instance stopped for a move starts again when the agent or the host restarts in the middle of it.
- An Incus that does not answer no longer delays the network, reverting changes and signs of life for other hosts.
- A new instance keeps the address it got from DHCP, so other hosts can reach it at once and not only after its restart.
- Removing a host also takes away its access to Incus on the other hosts, given when it moved instances to them.
- Instances can no longer send from the address of another instance: the agent sets `security.ipv4_filtering` on their NICs.
  An instance that uses more addresses, such as a router or one with a floating address, needs it set to `false`
  before the upgrade, see [Access and firewall](docs/access.md#traffic-between-instances).

## 26.12.1

- `init`, `join` and `upgrade` finish only after the agent answers, so the next command works right away.

## 26.12.0

First release: shared host network, stable instance addresses and moving, WireGuard clients, access groups,
a firewall with automatic revert, shared ACLs, TUI and web panel in English and Polish.
