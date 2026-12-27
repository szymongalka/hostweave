# Architecture

## How it works

- Create new instances in the web UI on the `net0` (shared) or `pub0` (isolated, 172.16.0.0/16) network.
  Within seconds of the first start the agent pins an address that is unique in the whole network. You can also enter one yourself:
  from 100.72.1.0 to 100.95.255.254 in `net0`, from 172.16.1.0 to 172.16.255.254 in `pub0`.
  The agent replaces any other address.
- If the address is already taken, the newer instance gets another one. A running instance starts using it after a restart.
- The web UI runs at `https://100.64.0.N:8443`, unless Incus already had a different address.
- The agent does not carry traffic. When it is down, the network keeps working.
- All hosts must be trusted: any of them can announce any address, and after the first
  move the source host has full access to Incus on the destination.

## Network

Hosts form a full WireGuard mesh. Inside it every pair has a GRE tunnel, over which BIRD exchanges routes using eBGP with BFD.
Incus announces each instance address to BIRD as a separate route, which is why an address can move to another host.
When two hosts cannot connect directly, traffic goes through a third.

| Range | Purpose |
|---|---|
| 100.64.0.0/13 | hosts, `100.64.0.N` |
| 100.72.0.0/13, 100.80.0.0/12 | instances in `net0` |
| 100.96.0.0/12 | internal clients |
| 100.112.0.0/12 | external clients |
| 172.16.0.0/16 | instances in the isolated `pub0` |
| 169.254.0.0/23 | tunnel addresses |

| Port | Reachable from | Purpose |
|---|---|---|
| UDP 51820 | the internet | host connections |
| UDP 51821 | the internet, public hosts | clients |
| TCP 7946 | only within the host network | agent state exchange |
| TCP 7443 | the host's internal address | panel, off by default |

The mesh MTU is 1304, and tunnels, instances and clients use 1280.

## State

There is no central server. Every host keeps a full copy of the registry in `/opt/hostweave/data` and sends changes to the others.
With two versions of an entry the newer one wins, and removals are remembered, so an old copy cannot undo them.
A host is considered unavailable after 30 s of silence.

Every few seconds the agent compares the registry with what is running on the system and fixes the differences.
It does not touch traffic, which is carried by the kernel, WireGuard and the routes from BIRD.

## Code

| Directory | Contents |
|---|---|
| `cmd/hostweave` | commands |
| `internal/mesh` | network model: hosts, addresses, clients, certificates, access; no system access |
| `internal/network` | WireGuard, GRE, BIRD, nftables |
| `internal/i18n` | Polish interface text |
| `internal/incus` | the Incus API |
| `internal/cluster` | all hosts as one Incus cluster, for the web UI |
| `internal/agent` | the network loop, state sync, API |
| `internal/instances` | the Incus loop: instance addresses, ACLs, certificates, moves |
| `internal/registry` | what this host knows about the network; the only thing the two loops share |
| `internal/api` | connections to the agent and request types |
| `internal/panel`, `web` | the panel server and interface |
| `internal/cert` | keys and files of Incus certificates |
| `internal/profile` | client profiles |
| `internal/setup` | installation, upgrade, leaving |
| `internal/system` | system commands and files |
| `internal/tui` | the text interface |
