// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Access, Cert, Client, Host, Instance, Policy, Settings, Stamp, View } from "./api";
import { t } from "./i18n";

export const adminGroup = "admin"; // built in: the whole network

export const places: [string, string][] = [
  ["all", t("whole network")],
  ["hosts", t("hosts")],
  ["instances", t("instances in net0")],
  ["isolated", t("instances in pub0")],
  ["clients", t("client devices")],
];

export const labelHelp = t("Up to 32 characters: lowercase letters a-z, digits and hyphens (not at the start or end).");
export const splitList = (s: string) => s.split(/[,\s]+/).filter(Boolean);
export const hostIP = (id: number) => `100.64.0.${id}`;
export const webui = (id: number) => `https://${hostIP(id)}:8443/ui/`;
export const clientLabel = (c: Client) => `${c.User}/${c.Name}`;
export const clientType = (c: Client) => (+c.IP.split(".")[1] < 112 ? "internal" : "external");
export const millis = (t: Stamp) => Number(t) / 1e6;

export const stale = (v: View, id: number) => !(v.Age[id] <= 30);

export const activeHosts = (v: View) => Object.values(v.State.Hosts).filter((h) => !h.Deleted && !h.Pending);

export function path(v: View, from: number, to: number) {
  const via = v.Status[from]?.Paths?.[to];
  if (!via) return "unreachable";
  return via === to ? "direct" : `via ${v.State.Hosts[via]?.Name}`;
}

// Puts numbers inside a text in their order: 100.72.1.9 before 100.72.1.17, and 26.12.9 before 26.12.10.
export const byNumbers = (s: string) => s.replace(/\d+/g, (n) => n.padStart(10, "0"));

export type Row = Instance & { key: string; host: number };

export const instanceRows = (v: View): Row[] =>
  activeHosts(v)
    .flatMap((h) => (v.Status[h.ID]?.Instances ?? []).map((i) => ({ ...i, key: `${h.ID}/${i.Project}/${i.Name}`, host: h.ID })))
    .sort((a, b) => a.Name.localeCompare(b.Name) || a.key.localeCompare(b.key));

export const instanceJobs = (v: View, i: Row) => (v.Status[i.host]?.Jobs ?? []).filter((j) => j.ID.startsWith(`${i.Project}/${i.Name}@`));

export const clientList = (v: View) =>
  Object.values(v.State.Clients)
    .filter((c) => !c.Deleted)
    .sort((a, b) => clientLabel(a).localeCompare(clientLabel(b)));

// Same rules as in internal/mesh/cert.go: a removed certificate stays on the list while some host still accepts it.
export const certWaits = (v: View, c: Cert) => activeHosts(v).filter((h) => (v.Status[h.ID]?.Certs ?? []).includes(c.Fingerprint) === c.Deleted);
export const certList = (v: View) =>
  Object.values(v.State.Certs ?? {})
    .filter((c) => !c.Deleted || certWaits(v, c).length > 0)
    .sort((a, b) => a.Name.localeCompare(b.Name) || a.Fingerprint.localeCompare(b.Fingerprint));
export const certState = (v: View, c: Cert, now: number): "being removed" | "expired" | "being added" | "active" =>
  c.Deleted ? "being removed" : now / 1000 >= c.Expires ? "expired" : certWaits(v, c).length ? "being added" : "active";

export function save(content: BlobPart, file: string, type: string) {
  const url = URL.createObjectURL(new Blob([content], { type }));
  Object.assign(document.createElement("a"), { href: url, download: file }).click();
  setTimeout(() => URL.revokeObjectURL(url), 1000); // Safari starts the download after a moment
}

// A client belongs to the host with the highest Claim, same as in the agent.
export function clientState(v: View, c: Client, now: number) {
  let via = 0;
  let claim = 0;
  let seen = 0;
  for (const [id, status] of Object.entries(v.Status)) {
    const stat = status.Clients?.[c.IP];
    if (!stat) continue;
    seen = Math.max(seen, stat.Handshake);
    if (stat.Claim > claim) [via, claim] = [+id, stat.Claim];
  }
  const fresh = via > 0 && now / 1000 - v.Status[via].Clients![c.IP].Handshake < 190;
  const state = c.Disabled ? "disabled" : !via ? "disconnected" : stale(v, via) ? "unknown" : fresh ? "connected" : "disconnected";
  return { state, seen, via: c.Disabled ? 0 : via };
}

export function ago(seconds: number, now: number) {
  if (!seconds) return t("never");
  const s = Math.max(0, Math.floor(now / 1000 - seconds));
  if (s < 120) return t("%d s ago", s);
  if (s < 7200) return t("%d min ago", Math.floor(s / 60));
  if (s < 172800) return t("%d h ago", Math.floor(s / 3600));
  return t("%d days ago", Math.floor(s / 86400));
}

export const nextStamp = (t: Stamp) => String(BigInt(t) + 1n);

// When a trial ends, every host returns to the previous version by itself and gives it the next number.
export function policyAt(a: Access, now: number) {
  const expired = a.Prev && now >= millis(a.Until);
  const { Locked, Rules, Groups, Users } = expired ? a.Prev! : a.Cur;
  return { policy: { Locked: Locked ?? [], Rules: Rules ?? [], Groups: Groups ?? {}, Users: Users ?? {} }, version: expired ? nextStamp(a.Updated) : String(a.Updated) };
}

// Users choose the names, so a plain obj[name] would also reach fields such as "constructor".
const get = (r: Policy["Groups"], key: string) => (r && Object.hasOwn(r, key) ? r[key] : []);

export const groupNames = (p: Policy) => [adminGroup, ...Object.keys(p.Groups ?? {}).sort()];
export const groupPlaces = (p: Policy, group: string) => (group === adminGroup ? ["all"] : get(p.Groups, group));
export const userGroups = (p: Policy, user: string) => get(p.Users, user);
export const members = (p: Policy, group: string) => Object.entries(p.Users ?? {}).filter(([, groups]) => groups.includes(group)).map(([user]) => user).sort();

export async function newKeys() {
  const pair = (await crypto.subtle.generateKey({ name: "X25519" }, true, ["deriveBits"])) as CryptoKeyPair;
  const jwk = await crypto.subtle.exportKey("jwk", pair.privateKey);
  const b64 = (s: string) => s.replace(/-/g, "+").replace(/_/g, "/").padEnd(44, "=");
  return { privateKey: b64(jwk.d!), publicKey: b64(jwk.x!) };
}

// Same as Path in internal/profile: an interface name in Linux can have at most 15 characters.
export const profileName = (h: Host) => `${h.Name.length > 15 ? `host_${h.ID}` : h.Name.toLowerCase()}.conf`;

// Same content as clientConfig in clients.go.
export const clientConfig = (c: Client, h: Host, s: Settings, privateKey: string) => `[Interface]
PrivateKey = ${privateKey}
Address = ${c.IP}/32
MTU = 1280
${s.DNS?.length ? `DNS = ${[...s.DNS, ...(s.Search ?? [])].join(", ")}\n` : ""}
[Peer]
PublicKey = ${h.PubKey}
Endpoint = ${h.Endpoint.replace(/:\d+$/, ":51821")}
AllowedIPs = 100.64.0.0/10, 172.16.0.0/16
PersistentKeepalive = ${c.Keepalive}
`;
