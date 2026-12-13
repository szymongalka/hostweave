// SPDX-License-Identifier: AGPL-3.0-or-later

import { useToastNotification } from "@canonical/react-components";
import { createContext, type ReactNode, useContext, useEffect, useRef, useState } from "react";
import { type Client, clientLabel, clients0, type Dns, dns0, type Entry, type Host, hosts0, type Instance, instances0, log0, policy0 } from "./data";
import { type Access, dropHost, type Policy, policyError, trialTime } from "./policy";

type Login = "certyfikat" | "OIDC";

function useStoreValue() {
  const toast = useToastNotification();
  const [login, setLogin] = useState<Login | null>(null);
  const [hosts, setHosts] = useState<Host[]>(hosts0);
  const [instances, setInstances] = useState<Instance[]>(instances0);
  const [clients, setClients] = useState<Client[]>(clients0);
  const [blockedIPs, setBlockedIPs] = useState<string[]>([]); // adresy usuniętych klientów, zablokowane na 30 dni
  const [log, setLog] = useState<Entry[]>(log0);
  const [access, setAccess] = useState<Access>({ cur: policy0, until: 0 });
  const latest = useRef(access); // akcje z otwartych okien działają zawsze na bieżącej wersji
  const [dns, setDns] = useState<Dns>(dns0);

  const record = (who: string, text: string, ok: boolean) => setLog((l) => [{ time: new Date().toLocaleString("sv-SE").slice(0, 16), who, text, ok }, ...l]);
  const note = (text: string, ok = true) => {
    record(login === "OIDC" ? "OIDC" : "certyfikat: macbook", text, ok);
    if (ok) toast.success(text, undefined, "Gotowe");
    else toast.failure("Nie udało się", new Error(text));
  };
  const hostName = (id?: number) => hosts.find((h) => h.id === id)?.name ?? "—";

  const store = (a: Access) => {
    latest.current = a;
    setAccess(a);
  };
  const expire = () => {
    const { prev, until } = latest.current;
    if (!prev || Date.now() < until) return false;
    store({ cur: prev, until: 0 });
    const text = "Cofnięto zmiany w dostępie: brak zatwierdzenia w ciągu 2 minut";
    record("agent", text, true);
    toast.caution(text, undefined, "Przywrócono poprzednią konfigurację");
    return true;
  };
  // Każda zmiana działa próbnie; kolejna odnawia czas i cofa się do tej samej zatwierdzonej wersji.
  const change = (text: string, apply: (p: Policy) => Policy) => {
    expire();
    const { cur, prev } = latest.current;
    const next = apply(cur);
    const error = JSON.stringify(next) === JSON.stringify(cur) ? "Bez zmian, tak już jest ustawione" : policyError(next);
    if (error) return note(error, false);
    store({ cur: next, prev: prev ?? cur, until: Date.now() + trialTime });
    note(`${text} (na próbę)`);
  };
  const settle = (keep: boolean) => {
    const { cur, prev } = latest.current;
    if (!prev || expire()) return;
    store({ cur: keep ? cur : prev, until: 0 });
    note(keep ? "Zatwierdzono zmiany w dostępie" : "Cofnięto zmiany w dostępie");
  };
  const removeHost = (h: Host) => {
    setHosts((l) => {
      const left = l.filter((o) => o.id !== h.id);
      const relay = left.find((o) => o.endpoint);
      return left.map((o) => ({
        ...o,
        paths: Object.fromEntries(Object.entries(o.paths).filter(([id]) => +id !== h.id).map(([id, p]) => [id, p === `przez ${h.name}` ? `przez ${relay?.name}` : p])),
      }));
    });
    setClients((l) => l.map((c) => (c.via === h.id ? { ...c, via: undefined } : c)));
    store(dropHost(latest.current, h.id));
    note(`Usunięto host ${h.name}`);
  };
  const removeClient = (c: Client) => {
    setClients((l) => l.filter((o) => o.ip !== c.ip));
    setBlockedIPs((l) => [...l, c.ip]);
    note(`Usunięto klienta ${clientLabel(c)}`);
  };

  useEffect(() => {
    if (!access.prev) return;
    // Co sekundę zamiast jednego długiego odliczania: działa też po uśpieniu komputera i zmianie zegara.
    const timer = setInterval(expire, 1000);
    return () => clearInterval(timer);
  }, [access]);

  const move = (name: string, to: number) => {
    const from = instances.find((i) => i.name === name)!;
    const set = (p: Partial<Instance>) => setInstances((l) => l.map((i) => (i.name === name ? { ...i, ...p } : i)));
    set({ status: "Przenoszenie" });
    setTimeout(() => {
      set({ host: to, status: from.status });
      note(`Przeniesiono instancję ${name} z ${hostName(from.host)} na ${hostName(to)}`);
    }, 3000);
  };

  const trialUntil = access.prev && access.until;
  return { login, setLogin, hosts, removeHost, policy: access.cur, trialUntil, change, settle, instances, clients, setClients, removeClient, blockedIPs, dns, setDns, log, note, hostName, move };
}

const Ctx = createContext<ReturnType<typeof useStoreValue> | null>(null);
export const useStore = () => useContext(Ctx)!;
export const Store = ({ children }: { children: ReactNode }) => <Ctx.Provider value={useStoreValue()}>{children}</Ctx.Provider>;
