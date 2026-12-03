// SPDX-License-Identifier: AGPL-3.0-or-later

import { useToastNotification } from "@canonical/react-components";
import { createContext, type ReactNode, useContext, useEffect, useState } from "react";
import { type Client, clients0, type Dns, dns0, type Entry, type Host, hosts0, type Instance, instances0, log0, type Rule, rules0 } from "./data";

type Login = "certyfikat" | "OIDC";

function useStoreValue() {
  const toast = useToastNotification();
  const [login, setLogin] = useState<Login | null>(null);
  const [hosts, setHosts] = useState<Host[]>(hosts0);
  const [instances, setInstances] = useState<Instance[]>(instances0);
  const [clients, setClients] = useState<Client[]>(clients0);
  const [log, setLog] = useState<Entry[]>(log0);
  const [rules, setRules] = useState<Rule[]>(rules0);
  const [dns, setDns] = useState<Dns>(dns0);

  const record = (who: string, text: string, ok: boolean) => setLog((l) => [{ time: new Date().toLocaleString("sv-SE").slice(0, 16), who, text, ok }, ...l]);
  const note = (text: string, ok = true) => {
    record(login === "OIDC" ? "OIDC" : "certyfikat: macbook", text, ok);
    if (ok) toast.success(text, undefined, "Gotowe");
    else toast.failure("Nie udało się", new Error(text));
  };
  const hostName = (id?: number) => hosts.find((h) => h.id === id)?.name ?? "—";

  // Niepotwierdzona próba zapory cofa się także po opuszczeniu strony Firewall.
  useEffect(() => {
    const timers = hosts.flatMap((h) =>
      h.trialUntil
        ? setTimeout(() => {
            const text = `Cofnięto zaporę na ${h.name}: brak potwierdzenia`;
            setHosts((l) => l.map((o) => (o.id === h.id ? { ...o, trialUntil: undefined } : o)));
            record("agent", text, true);
            toast.caution(text, undefined, "Zapora wyłączona");
          }, h.trialUntil - Date.now())
        : [],
    );
    return () => timers.forEach(clearTimeout);
  }, [hosts]);

  const move = (name: string, to: number) => {
    const from = instances.find((i) => i.name === name)!;
    const set = (p: Partial<Instance>) => setInstances((l) => l.map((i) => (i.name === name ? { ...i, ...p } : i)));
    set({ status: "Przenoszenie" });
    setTimeout(() => {
      set({ host: to, status: from.status });
      note(`Przeniesiono instancję ${name} z ${hostName(from.host)} na ${hostName(to)}`);
    }, 3000);
  };

  return { login, setLogin, hosts, setHosts, instances, clients, setClients, rules, setRules, dns, setDns, log, note, hostName, move };
}

const Ctx = createContext<ReturnType<typeof useStoreValue> | null>(null);
export const useStore = () => useContext(Ctx)!;
export const Store = ({ children }: { children: ReactNode }) => <Ctx.Provider value={useStoreValue()}>{children}</Ctx.Provider>;
