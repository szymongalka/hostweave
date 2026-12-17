// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Access, Client, Host, Instance, Policy, Settings, Stamp, View } from "./api";

export const adminGroup = "admin"; // wbudowana: cała sieć

export const places: [string, string][] = [
  ["all", "cała sieć"],
  ["hosts", "hosty"],
  ["instances", "instancje w net0"],
  ["isolated", "instancje w pub0"],
  ["clients", "urządzenia klientów"],
];

export const labelHelp = "Do 32 znaków: małe litery bez polskich znaków, cyfry i myślniki (nie na początku ani końcu).";
export const splitList = (s: string) => s.split(/[,\s]+/).filter(Boolean);
export const hostIP = (id: number) => `100.64.0.${id}`;
export const webui = (id: number) => `https://${hostIP(id)}:8443/ui/`;
export const clientLabel = (c: Client) => `${c.User}/${c.Name}`;
export const clientType = (c: Client) => (+c.IP.split(".")[1] < 112 ? "wewnętrzny" : "zewnętrzny");
export const millis = (t: Stamp) => Number(t) / 1e6;

export const stale = (v: View, id: number) => !(v.Age[id] <= 30);

export const activeHosts = (v: View) => Object.values(v.State.Hosts).filter((h) => !h.Deleted && !h.Pending);

export function path(v: View, from: number, to: number) {
  const via = v.Status[from]?.Paths?.[to];
  if (!via) return "brak łączności";
  return via === to ? "bezpośrednio" : `przez ${v.State.Hosts[via]?.Name}`;
}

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

// Klient należy do hosta z najwyższym Claim, tak samo jak w agencie.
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
  const state = c.Disabled ? "Wyłączony" : !via ? "Niepołączony" : stale(v, via) ? "Nieznany" : fresh ? "Połączony" : "Niepołączony";
  return { state, seen, via: c.Disabled ? 0 : via };
}

export function ago(seconds: number, now: number) {
  if (!seconds) return "nigdy";
  const s = Math.max(0, Math.floor(now / 1000 - seconds));
  if (s < 120) return `${s} s temu`;
  if (s < 7200) return `${Math.floor(s / 60)} min temu`;
  if (s < 172800) return `${Math.floor(s / 3600)} godz. temu`;
  return `${Math.floor(s / 86400)} dni temu`;
}

export const nextStamp = (t: Stamp) => String(BigInt(t) + 1n);

// Po terminie próby każdy host sam wraca do poprzedniej wersji i nadaje jej następny numer.
export function policyAt(a: Access, now: number) {
  const expired = a.Prev && now >= millis(a.Until);
  const { Locked, Rules, Groups, Users } = expired ? a.Prev! : a.Cur;
  return { policy: { Locked: Locked ?? [], Rules: Rules ?? [], Groups: Groups ?? {}, Users: Users ?? {} }, version: expired ? nextStamp(a.Updated) : String(a.Updated) };
}

// Nazwy podaje użytkownik, więc zwykły odczyt obj[name] trafiłby też w pola takie jak "constructor".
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

// Nazwa interfejsu w Linuksie może mieć najwyżej 15 znaków.
export const profileName = (h: Host) => `${h.Name.length > 15 ? `h${h.ID}` : h.Name.toLowerCase()}.conf`;

// Ta sama treść co clientConfig w clients.go.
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
