# Contributing

    make test    # gofmt, vet and tests
    make         # panel and program for linux/amd64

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
- A change in behaviour comes with a test. Try network and firewall changes on test hosts as well.
- A new version must understand the previous version's state and messages, because hosts are upgraded one by one.
- Everything is written in English. The Polish interface text is in `internal/i18n/pl.json`; a test fails if a message is missing.
- A commit does one thing, and its title is in English, in the imperative mood.

## Repository data

In code, tests and screenshots use only the `example.com` domain and addresses from the documentation ranges
(192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24). Your own domain, hosts, accounts and keys
belong in the configuration on the host, never in the repository.

By submitting a change, you agree to the AGPL-3.0-or-later license.
