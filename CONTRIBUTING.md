# Contributing

    make test    # gofmt, vet and tests
    make         # panel and program for linux/amd64
    make lab     # a test on four real hosts

`make lab` builds the program and installs it on four hosts made of Incus containers: a public one, two behind one NAT and one behind
another. It starts with the latest release, upgrades, and then checks joining, direct connections, new instances, moves, failures and
changes of address. It takes about 15 minutes, prints one line per check and shows details only when one fails. It needs a Linux
machine with Incus, btrfs-progs, 6 GB of memory and 15 GB of disk; a virtual machine is fine. From another computer, also a Mac:

    make lab LAB="ssh root@lab.example.com"

With `KEEP=1` the hosts stay for a closer look. GitHub runs the same for every pull request.

    make release URL=https://example.com/26.12.0    # also install.sh for files served from that address

A pushed version tag builds and publishes a release on GitHub.
The `latest` address in the documentation skips pre-releases; install those from `releases/download/TAG/install.sh`.

To run only the panel interface, on sample data and without the agent, use `cd web && npm run dev`.
The program and tests also work without building the panel.

To check a new version of the Incus web UI, build it and open it over simulated hosts:

    HOSTWEAVE_UI=path/to/build/ui go test -run TestDemo -timeout 0 -v ./internal/cluster

`internal/cluster` depends on what the web UI expects from a cluster. Never change the web UI itself for it.

## Rules

- Choose the simplest solution. A new dependency, option or layer must have a concrete reason.
- A change in behaviour comes with a test. Try network and Incus changes with `make lab` as well.
- The network loop never waits for Incus, a command or another host while it holds the lock of the registry.
- A new version must understand the previous version's state and messages, because hosts are upgraded one by one.
- Everything is written in English. The Polish interface text is in `internal/i18n/pl.json`; a test fails if a message is missing.
- A commit does one thing, and its title is in English, in the imperative mood.

## Repository data

In code, tests and screenshots use only the `example.com` domain and addresses from the documentation ranges
(192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24). Your own domain, hosts, accounts and keys
belong in the configuration on the host, never in the repository.

By submitting a change, you agree to the AGPL-3.0-or-later license.
