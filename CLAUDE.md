# Guide for working on Hostweave

Hostweave joins standalone Incus hosts into one WireGuard network. One Go binary runs on every host as a command, a text
interface and an agent; `web/` is the optional panel. Read [docs/architecture.md](docs/architecture.md) before a larger change:
it explains the network and lists every package. The rules in [CONTRIBUTING.md](CONTRIBUTING.md) apply.

## Where to look

| Task | Start here |
|---|---|
| Hosts do not connect, NAT, endpoints, domain names | `internal/network/endpoint.go`, `wireguard.go` |
| Routes, BGP | `internal/network/bird.go`, `network.go` |
| Firewall, client access | `internal/network/firewall.go`, `clients.go`, `internal/mesh/policy.go`, `internal/agent/policy.go` |
| What is shared between hosts and how it merges | `internal/mesh/state.go` |
| The network loop, exchange of state | `internal/agent/agent.go`, `sync.go` |
| Requests from commands, the panel and other hosts | `internal/agent/server.go`, `internal/api` |
| Addresses of instances | `internal/instances/addresses.go` |
| Moving instances, resuming after a crash | `internal/instances/move.go`, `resume.go` |
| ACLs, certificates, changes a host has missed | `internal/instances/acl.go`, `certs.go`, `missed.go` |
| Remote Incus: all hosts as one cluster | `internal/cluster` |
| Installation, joining, upgrade, leaving | `install.sh`, `internal/setup` |
| A command | `cmd/hostweave/main.go` |

## How to test

    go test ./internal/instances    # the package you change, seconds
    make test                       # everything with the race detector, about a minute
    make lab LAB="ssh root@HOST"    # four real hosts, about 10 minutes

- `make lab` is the only test of WireGuard, NAT, BIRD, Incus and upgrades working together. Run it after a change in `network`,
  `agent`, `instances`, `registry`, `setup` or `install.sh`. It prints one line per check; the full logs stay in the directory
  it prints. With `KEEP=1` look around with `incus exec hw-lab-a -- hostweave status`. A new kind of failure gets a check in `test/lab.sh`.
- In unit tests `internal/incus/incustest` replaces Incus. `system.StateDir` and `incus.SocketPath` are variables for tests.
- Test on test hosts only, never on hosts somebody uses.

## Rules that are easy to break

- **Locks.** `registry.Registry` is locked by its user, briefly and with `defer`. Never run a command, call Incus or ask
  another host with the lock held: the network loop needs it to report signs of life and to revert changes.
- **Two loops.** `agent` (network) and `instances` (Incus) meet only in the registry. Do not make the network wait for Incus.
  A goroutine that handles data from Incus or from other hosts runs under `system.Guard`, because a panic ends the whole agent.
- **Mixed versions.** Hosts are upgraded one by one. A new field needs a zero value that means "as before". A value that the
  previous version would reject may be saved only when all hosts are new enough, see `canUse` in `internal/agent/hosts.go`.
- **State.** The newest `Updated` wins. Change it with `mesh.Stamp`, mark an entry as deleted instead of removing it, and call `Save`.
- **Texts.** English in the code, Polish in `internal/i18n/pl.json`. The key is the whole English text, so changing one changes the other.
  The panel uses the same file. `TestPolishIsComplete` finds what is missing.
- **Repository data.** Only `example.com` and documentation addresses. No real hosts, domains, accounts or keys, also in tests and commits.

## Known traps

- Incus reports a starting instance as `Stopped` until the start is complete, and an instance has no address until DHCP
  gives one. Never assign an address to an instance that has not had one yet: this blocks its first start or gives other
  hosts a wrong address.
- WireGuard tells only the time of the last handshake, which are up to 3 minutes apart. `Peer.Alive` counts received bytes instead.
- Most routers do not send packets for their own public address back inside (no hairpin NAT), so two hosts behind one of them
  need their local addresses.
- A Linux router that accepts unsolicited packets remembers them, and then gives the host behind it another port, so opening
  the way from both sides fails. The routers in `test/lab.sh` drop them, like the ones at home.
- Incus does not add a certificate twice: after a host leaves and returns, the old trust has to be revoked first.
- `/var/lib/incus` must not be copied between hosts: they would have the same certificate.
- Docker sets the `FORWARD` policy to `DROP`, which cuts off the bridges of Incus.
- In Bash `set -e` does nothing inside a function called from a condition. That is why `test/lab.sh` runs every check as a separate process.
- Program output is written for people. Scripts should read `hostweave status --json`.

## Release

Rename `Unreleased` in `CHANGELOG.md` to the version, merge to `main`, and push a tag like `26.12.6`: `.github/workflows/release.yml`
builds and publishes it. Versions are year, month and patch. `make lab` must pass before the tag.
