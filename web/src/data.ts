// SPDX-License-Identifier: AGPL-3.0-or-later

// Przykładowe dane makiety. Docelowo to samo zwróci agent.
export type Host = { id: number; name: string; kind: "publiczny" | "za NAT" | "za CGNAT"; endpoint?: string; online: boolean; paths: Record<number, string>; version: string };
export type Instance = { name: string; type: "Kontener" | "VM"; host: number; ip: string; network: "net0" | "pub0"; status: "Działa" | "Zatrzymana" | "Przenoszenie"; project: string };
export type Client = { name: string; ip: string; group: "internal" | "external"; keepalive: number; publicKey: string; via?: number; seen: string; enabled: boolean };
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
  { name: "laptop", ip: "100.96.0.10", group: "internal", keepalive: 5, publicKey: "przykładowy-klucz-laptop", via: 1, seen: "4 s temu", enabled: true },
  { name: "telefon", ip: "100.96.0.11", group: "internal", keepalive: 25, publicKey: "przykładowy-klucz-telefon", via: 2, seen: "19 s temu", enabled: true },
  { name: "ksiegowosc", ip: "100.112.0.10", group: "external", keepalive: 25, publicKey: "przykładowy-klucz-ksiegowosc", seen: "3 dni temu", enabled: true },
];

export const log0: Entry[] = [
  { time: "2026-12-26 14:02", who: "certyfikat: macbook", text: "Przeniesiono instancję git z waw-1 na fra-1", ok: true },
  { time: "2026-12-26 13:40", who: "OIDC", text: "Dodano klienta telefon (100.96.0.11)", ok: true },
  { time: "2026-12-26 13:12", who: "OIDC", text: "Odrzucono logowanie: konto spoza listy", ok: false },
  { time: "2026-12-25 20:15", who: "TUI: root na waw-1", text: "Dołączono host biuro", ok: true },
];

export const hostIP = (id: number) => `100.64.0.${id}`;

export function freeIP(group: Client["group"], clients: Client[]) {
  const prefix = group === "internal" ? "100.96.0." : "100.112.0.";
  for (let i = 10; ; i++) if (!clients.some((c) => c.ip === prefix + i)) return prefix + i;
}

// Klucz powstaje w przeglądarce; na serwer pójdzie tylko część publiczna.
export async function newKeys() {
  const pair = (await crypto.subtle.generateKey({ name: "X25519" }, true, ["deriveBits"])) as CryptoKeyPair;
  const jwk = await crypto.subtle.exportKey("jwk", pair.privateKey);
  const b64 = (s: string) => s.replace(/-/g, "+").replace(/_/g, "/").padEnd(44, "=");
  return { privateKey: b64(jwk.d!), publicKey: b64(jwk.x!) };
}

export const clientConfig = (c: Client, h: Host, privateKey: string) => `[Interface]
PrivateKey = ${privateKey}
Address = ${c.ip}/32
MTU = 1280

[Peer]
# ${h.name} (przykładowy klucz serwera)
PublicKey = ${btoa(`przykladowy-klucz-hosta-${h.id}`.padEnd(32, "x").slice(0, 32))}
Endpoint = ${h.endpoint!.split(":")[0]}:51821
AllowedIPs = 100.64.0.0/10, 172.16.0.0/16
PersistentKeepalive = ${c.keepalive}
`;
