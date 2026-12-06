// SPDX-License-Identifier: AGPL-3.0-or-later

import { isInternal, normCIDR, portRange, type Rule, sameRule } from "./data";

// Cała konfiguracja dostępu. Zmienia się i cofa w całości, tak jak Policy w policy.go.
export type Policy = {
  locked: number[]; // hosty z włączoną zaporą
  rules: Rule[];
  groups: Record<string, string[]>; // grupa -> miejsca
  users: Record<string, string[]>; // użytkownik -> grupy
};

// prev to ostatnia zatwierdzona wersja; jest tylko w czasie próby.
export type Access = { cur: Policy; prev?: Policy; until: number };

export const trialTime = 2 * 60 * 1000;
export const adminGroup = "admin"; // wbudowana: cała sieć

export const places: [string, string][] = [
  ["all", "cała sieć"],
  ["hosts", "hosty"],
  ["instances", "instancje w net0"],
  ["isolated", "instancje w pub0"],
  ["clients", "urządzenia klientów"],
];

// Nazwy podaje użytkownik, więc zwykły odczyt obj[name] trafiłby też w pola takie jak "constructor".
const get = (r: Record<string, string[]>, key: string) => (Object.hasOwn(r, key) ? r[key] : []);

export function setKey(r: Record<string, string[]>, key: string, list: string[]) {
  const rest = Object.entries(r).filter(([k]) => k !== key);
  return Object.fromEntries((list.length ? [...rest, [key, list] as const] : rest).sort(([a], [b]) => (a < b ? -1 : 1)));
}

export const groupNames = (p: Policy) => [adminGroup, ...Object.keys(p.groups).sort()];
export const groupPlaces = (p: Policy, group: string) => (group === adminGroup ? ["all"] : get(p.groups, group));
export const userGroups = (p: Policy, user: string) => get(p.users, user);
export const members = (p: Policy, group: string) => Object.keys(p.users).filter((u) => p.users[u].includes(group)).sort();

// Zwraca miejsce w zapisie kanonicznym albo opis błędu.
export function parseTarget(s: string): { target: string } | { error: string } {
  const [, where, port] = /^([^:]*)(?::(.*))?$/s.exec(s.toLowerCase())!;
  let target = where;
  if (!places.some(([name]) => name === where)) {
    const net = where.includes(":") ? undefined : normCIDR(where);
    if (!net) return { error: `Nieprawidłowe miejsce „${s}”. Podaj all, hosts, instances, isolated, clients albo adres, np. 100.80.0.5:443.` };
    if (!isInternal(net)) return { error: `${net} leży poza siecią Hostweave.` };
    target = net.replace(/\/32$/, "");
  }
  if (port === undefined) return { target };
  const [ports, proto = "tcp", rest] = port.split("/");
  if (rest !== undefined || (proto !== "tcp" && proto !== "udp")) return { error: `„${s}”: protokół musi być tcp albo udp.` };
  const [lo, hi] = portRange(ports);
  if (lo < 1 || hi > 65535 || lo > hi) return { error: `„${s}”: podaj port od 1 do 65535 albo zakres, np. 8000-8100.` };
  return { target: `${target}:${lo === hi ? lo : `${lo}-${hi}`}/${proto}` };
}

export function normTargets(list: string[]): { targets: string[]; error?: string } {
  const targets = new Set<string>();
  for (const s of list) {
    const r = parseTarget(s);
    if ("error" in r) return { targets: [], error: r.error };
    targets.add(r.target);
  }
  return { targets: [...targets].sort(), error: targets.size ? undefined : "Podaj co najmniej jedno miejsce." };
}

// Ostatnia kontrola przed zapisem: konfiguracja mogła się cofnąć, gdy formularz był otwarty.
export function policyError(p: Policy) {
  const missing = Object.values(p.users).flat().find((g) => !groupNames(p).includes(g));
  if (missing) return `Nie ma grupy ${missing}`;
  if (p.rules.some((a, i) => p.rules.some((b, j) => i < j && sameRule(a, b)))) return "Taka reguła już istnieje";
}

// Usunięty host znika także z wersji do cofnięcia.
export function dropHost(a: Access, id: number): Access {
  const clean = (p: Policy): Policy => ({ ...p, locked: p.locked.filter((h) => h !== id), rules: p.rules.filter((r) => r.host !== id) });
  return { ...a, cur: clean(a.cur), prev: a.prev && clean(a.prev) };
}
