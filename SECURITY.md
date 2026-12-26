# Security

## Reporting vulnerabilities

Do not describe a vulnerability in a public issue. In the GitHub repository use
Security → Report a vulnerability. Fixes go into the latest version.

## Trust model

- Hosts in one network trust each other. They share a secret, any of them can announce any address and change the registry,
  and after the first move the source host has full access to Incus on the destination. Compromising one host endangers
  the whole network.
- Removing a host takes away its key and the Incus certificates Hostweave gave it. If the host was compromised, check also
  `incus config trust list` on the others, because full access let it add certificates of its own.
- WireGuard clients are not trusted. Their access is limited by the host they are connected to.
- Instances in `net0` can reach each other until Incus ACLs restrict them.
- The panel is for a single administrator who has full control over the network.
- A client's private key is generated in the TUI, in a command or in the browser and never reaches the agent.
