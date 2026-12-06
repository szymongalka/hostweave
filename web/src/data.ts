// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Policy } from "./policy";

// Przykładowe dane makiety. Docelowo to samo zwróci agent.
export type Host = { id: number; name: string; kind: "publiczny" | "za NAT" | "za CGNAT"; endpoint?: string; online: boolean; paths: Record<number, string>; version: string };
export type Instance = { name: string; type: "Kontener" | "VM"; host: number; ip: string; network: "net0" | "pub0"; status: "Działa" | "Zatrzymana" | "Przenoszenie"; project: string };
export type Client = { user: string; name: string; ip: string; type: "wewnętrzny" | "zewnętrzny"; keepalive: number; publicKey: string; via?: number; seen: string; enabled: boolean };
// Host 0 oznacza wszystkie; from to "internet" albo CIDR spoza sieci Hostweave.
export type Rule = { id: number; host: number; proto: "tcp" | "udp"; ports: string; from: string; note: string };
export type Dns = { servers: string[]; search: string[] };
export type Entry = { time: string; who: string; text: string; ok: boolean };

export const hosts0: Host[] = [
  { id: 1, name: "waw-1", kind: "publiczny", endpoint: "198.51.100.11:51820", online: true, paths: { 2: "bezpośrednio", 3: "bezpośrednio", 4: "bezpośrednio" }, version: "7.8" },
  { id: 2, name: "fra-1", kind: "publiczny", endpoint: "203.0.113.20:51820", online: true, paths: { 1: "bezpośrednio", 3: "bezpośrednio", 4: "bezpośrednio" }, version: "7.8" },
  { id: 3, name: "dom", kind: "za NAT", online: true, paths: { 1: "bezpośrednio", 2: "bezpośrednio", 4: "przez waw-1" }, version: "7.8" },
  { id: 4, name: "biuro", kind: "za CGNAT", online: true, paths: { 1: "bezpośrednio", 2: "bezpośrednio", 3: "przez waw-1" }, version: "7.8" },
];

export const instances0: Instance[] = [
  { name: "baza", type: "Kontener", host: 1, ip: "100.72.1.4", network: "net0", status: "Działa", project: "default" },
  { name: "git", type: "Kontener", host: 2, ip: "100.72.1.9", network: "net0", status: "Działa", project: "default" },
  { name: "kopie", type: "VM", host: 3, ip: "100.72.1.17", network: "net0", status: "Działa", project: "default" },
  { name: "monitoring", type: "Kontener", host: 1, ip: "100.72.1.21", network: "net0", status: "Działa", project: "default" },
  { name: "strona", type: "Kontener", host: 2, ip: "172.16.1.3", network: "pub0", status: "Działa", project: "uslugi" },
  { name: "testy", type: "VM", host: 4, ip: "100.72.1.30", network: "net0", status: "Zatrzymana", project: "default" },
];

export const clients0: Client[] = [
  { user: "jan", name: "laptop", ip: "100.96.0.10", type: "wewnętrzny", keepalive: 5, publicKey: "przykładowy-klucz-laptop", via: 1, seen: "4 s temu", enabled: true },
  { user: "jan", name: "telefon", ip: "100.96.0.11", type: "wewnętrzny", keepalive: 25, publicKey: "przykładowy-klucz-telefon", via: 2, seen: "19 s temu", enabled: true },
  { user: "anna", name: "ksiegowosc", ip: "100.112.0.10", type: "zewnętrzny", keepalive: 25, publicKey: "przykładowy-klucz-ksiegowosc", seen: "3 dni temu", enabled: true },
  { user: "piotr", name: "tablet", ip: "100.112.0.11", type: "zewnętrzny", keepalive: 25, publicKey: "przykładowy-klucz-tablet", via: 2, seen: "11 s temu", enabled: true },
];

export const policy0: Policy = {
  locked: [1, 2],
  rules: [
    { id: 1, host: 0, proto: "tcp", ports: "22", from: "203.0.113.0/24", note: "SSH z biura" },
    { id: 2, host: 1, proto: "tcp", ports: "443", from: "internet", note: "Strona WWW" },
    { id: 3, host: 2, proto: "tcp", ports: "8000-8100", from: "198.51.100.0/24", note: "Usługi dla partnera" },
  ],
  groups: {
    ksiegowosc: ["172.16.1.3:443/tcp"],
    programisci: ["100.72.1.9:22/tcp", "100.72.1.9:443/tcp", "isolated"],
  },
  users: { anna: ["ksiegowosc"], jan: ["admin"] },
};

export const dns0: Dns = { servers: [], search: ["internal.example.com", "app.example.com"] };

export const log0: Entry[] = [
  { time: "2026-12-26 14:02", who: "certyfikat: macbook", text: "Przeniesiono instancję git z waw-1 na fra-1", ok: true },
  { time: "2026-12-26 13:40", who: "OIDC", text: "Dodano klienta jan/telefon (100.96.0.11)", ok: true },
  { time: "2026-12-26 13:12", who: "OIDC", text: "Odrzucono logowanie: konto spoza listy", ok: false },
  { time: "2026-12-25 20:15", who: "TUI: root na waw-1", text: "Dołączono host biuro", ok: true },
];

export const hostIP = (id: number) => `100.64.0.${id}`;

export const clientLabel = (c: Client) => `${c.user}/${c.name}`;
export const labelRE = /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/;
export const labelHelp = "Do 32 znaków: małe litery bez polskich znaków, cyfry i myślniki (nie na początku ani końcu).";
export const domainRE = /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9-]{2,}$/;
export const isIPv4 = (s: string) => /^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(?!$)|$)){4}$/.test(s);
export const splitList = (s: string) => s.split(/[,\s]+/).filter(Boolean);

// Porty, na których polega sama sieć.
const reservedPorts = { tcp: [179, 1790, 7946], udp: [3784, 3785, 4784] };

export const portRange = (s: string) => {
  const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(s.trim());
  return m ? [+m[1], +(m[2] ?? m[1])] : [0, 0];
};

export function normPorts(s: string) {
  const [lo, hi] = portRange(s);
  return lo === hi ? String(lo) : `${lo}-${hi}`;
}

export function portsError(s: string, proto: Rule["proto"]) {
  const [lo, hi] = portRange(s);
  if (lo < 1 || hi > 65535 || lo > hi) return "Podaj port od 1 do 65535 albo zakres, np. 8000-8100.";
  const reserved = reservedPorts[proto].find((p) => p >= lo && p <= hi);
  return reserved && `Port ${reserved}/${proto} obsługuje samą sieć i pozostaje zamknięty.`;
}

// Zwraca sieć z wyzerowaną częścią hosta; pojedynczy adres dostaje pełną maskę.
export function normCIDR(s: string) {
  const [addr, len, rest] = s.trim().split("/");
  const v6 = addr.includes(":");
  const [size, width] = v6 ? [128, 16] : [32, 8];
  const bits = len === undefined ? size : /^(0|[1-9]\d{0,2})$/.test(len) ? +len : -1;
  if (rest !== undefined || bits < 0 || bits > size) return undefined;
  const mask = (part: number, i: number) => part & ~((1 << (width - Math.min(width, Math.max(0, bits - i * width)))) - 1);
  if (!v6) return isIPv4(addr) ? `${addr.split(".").map((p, i) => mask(+p, i)).join(".")}/${bits}` : undefined;
  if (!/^[\da-f:.]+$/i.test(addr) || !URL.canParse(`http://[${addr}]`)) return undefined;
  const canonical = (a: string) => new URL(`http://[${a}]`).hostname.slice(1, -1);
  const [left, right] = canonical(addr).split("::").map((h) => (h ? h.split(":") : []));
  const groups = right ? [...left, ...Array<string>(8 - left.length - right.length).fill("0"), ...right] : left;
  return `${canonical(groups.map((g, i) => mask(parseInt(g, 16), i).toString(16)).join(":"))}/${bits}`;
}

// Mówi, czy cała sieć (zapis z normCIDR) mieści się w puli Hostweave.
export function isInternal(net: string) {
  const [addr, bits] = net.split("/");
  const [a, b] = addr.split(".").map(Number);
  return (a === 100 && b >= 64 && b < 128 && +bits >= 10) || (a === 172 && b === 16 && +bits >= 16);
}

export function cidrError(s: string) {
  const net = normCIDR(s);
  if (!net) return "Podaj sieć, np. 203.0.113.0/24.";
  if (net.endsWith("/0")) return "To cały internet. Wybierz „Internet” w polu „Dostęp z”.";
  return isInternal(net) ? "To sieć Hostweave. Dostęp klientów ustawiają grupy na stronie Dostęp." : undefined;
}

export const noteError = (s: string) => ([...s.trim()].length > 60 || /[\x00-\x1f\x7f]/.test(s) ? "Opis może mieć do 60 znaków w jednym wierszu." : undefined);

export const sameRule = (a: Omit<Rule, "id">, b: Omit<Rule, "id">) => a.host === b.host && a.proto === b.proto && a.ports === b.ports && a.from === b.from;
export const sortRules = (l: Rule[]) => [...l].sort((a, b) => a.host - b.host || portRange(a.ports)[0] - portRange(b.ports)[0] || (a.proto + a.from).localeCompare(b.proto + b.from));

export function freeIP(type: Client["type"], clients: Client[]) {
  const prefix = type === "wewnętrzny" ? "100.96.0." : "100.112.0.";
  for (let i = 10; ; i++) if (!clients.some((c) => c.ip === prefix + i)) return prefix + i;
}

// Klucz powstaje w przeglądarce; na serwer pójdzie tylko część publiczna.
export async function newKeys() {
  const pair = (await crypto.subtle.generateKey({ name: "X25519" }, true, ["deriveBits"])) as CryptoKeyPair;
  const jwk = await crypto.subtle.exportKey("jwk", pair.privateKey);
  const b64 = (s: string) => s.replace(/-/g, "+").replace(/_/g, "/").padEnd(44, "=");
  return { privateKey: b64(jwk.d!), publicKey: b64(jwk.x!) };
}

// Nazwa interfejsu w Linuksie może mieć najwyżej 15 znaków.
export function profileName(c: Client, h: Host) {
  const host = h.name.length > 8 ? `h${h.id}` : h.name.toLowerCase();
  return `${c.name.slice(0, 14 - host.length)}-${host}.conf`;
}

export const clientConfig = (c: Client, h: Host, dns: Dns, privateKey: string) => `[Interface]
PrivateKey = ${privateKey}
Address = ${c.ip}/32
MTU = 1280
${dns.servers.length ? `DNS = ${[...dns.servers, ...dns.search].join(", ")}\n` : ""}
[Peer]
# ${h.name} (przykładowy klucz serwera)
PublicKey = ${btoa(`przykladowy-klucz-hosta-${h.id}`.padEnd(32, "x").slice(0, 32))}
Endpoint = ${h.endpoint!.split(":")[0]}:51821
AllowedIPs = 100.64.0.0/10, 172.16.0.0/16
PersistentKeepalive = ${c.keepalive}
`;
