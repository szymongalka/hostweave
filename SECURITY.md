# Security

## Reporting vulnerabilities

Do not describe a vulnerability in a public issue. In the GitHub repository use
Security → Report a vulnerability. Fixes go into the latest version.

## Trust model

- Hosts in one network trust each other. They share a secret, any of them can announce any address and change the registry,
  and after the first move the source host has full access to Incus on the destination. Compromising one host endangers
  the whole network.
- Agents pass each other's requests to Incus, which the panel needs to show all hosts together. An agent accepts them
  only over WireGuard and with the shared secret. Root on one host therefore means full control over Incus on all of them.
- Changes that wait for an offline host are kept in the state of every host, readable only by root, with their values,
  for example passwords in the cloud-init of a profile. The values are removed once the host has made the changes.
- Removing a host takes away its key and the Incus certificates Hostweave gave it. If the host was compromised, check also
  `incus config trust list` on the others, because full access let it add certificates of its own.
- WireGuard clients are not trusted. Their access is limited by the host they are connected to.
- Instances in `net0` can reach each other until Incus ACLs restrict them.
- The panel is for a single administrator who has full control over the network. Any login, also through OIDC, is enough
  to create an Incus certificate, which keeps working after the session ends. After an unwanted login check `hostweave cert`.
- A certificate added in Hostweave gives full control over Incus on every host, which means root on the hosts, and opens the panel.
  Any host can add one. A host that is offline accepts a removed certificate until it is back.
- Private keys of clients and certificates are generated in the TUI, in a command or in the browser and never reach the agent.
  A `.p12` file uses old encryption, because macOS refuses newer; its long random password protects it. Keep them apart.
