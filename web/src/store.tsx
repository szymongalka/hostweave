// SPDX-License-Identifier: AGPL-3.0-or-later

import { useToastNotification } from "@canonical/react-components";
import { createContext, type ReactNode, useContext, useEffect, useRef, useState } from "react";
import { type Job, parse, type PolicyReq, post, request, type Session, Unauthorized, type View } from "./api";
import { Login, Waiting } from "./login";
import { activeHosts, millis, nextStamp, policyAt } from "./model";

type Link = { session?: Session; view?: View; now: number; skew: number; offline: boolean; out: boolean; expired: boolean; oidc: boolean };

const value = (link: Link, view: View, session: Session) => ({
  ...link,
  view,
  session,
  hosts: activeHosts(view),
  ...policyAt(view.State.Access, link.now),
  trialUntil: view.State.Access.Prev && millis(view.State.Access.Until),
  hostName: (id: number) => view.State.Hosts[id]?.Name || "—",
});

type Actions = {
  busy: boolean;
  send: <T>(path: string, body: unknown, done: string) => Promise<T | undefined>;
  change: (q: PolicyReq, done: string) => Promise<unknown>;
  move: (body: unknown, done: string) => Promise<void>;
  logout: () => Promise<void>;
};

const Ctx = createContext<(ReturnType<typeof value> & Actions) | null>(null);
export const useStore = () => useContext(Ctx)!;

export const Store = ({ children }: { children: ReactNode }) => {
  const toast = useToastNotification();
  const [link, setLink] = useState<Link>({ now: 0, skew: 0, offline: false, out: false, expired: false, oidc: false });
  const [busy, setBusy] = useState(false);
  const latest = useRef(link);
  const pending = useRef<AbortController>(undefined);
  const moving = useRef(new Set<string>());

  const update = (part: Partial<Link>) => {
    latest.current = { ...latest.current, ...part };
    setLink(latest.current);
  };
  const lost = (e: unknown) => {
    if (e instanceof Unauthorized) {
      pending.current?.abort(); // spóźniona odpowiedź nie może przywrócić widoku po wylogowaniu
      pending.current = undefined;
      update({ out: true, expired: latest.current.expired || !!latest.current.view, view: undefined, offline: false, oidc: e.oidc ?? latest.current.session?.OIDC ?? false });
      return;
    }
    // Bez nowych danych czas płynie dalej: hosty się starzeją, a próba zmian mija.
    const { view, skew, now: before } = latest.current;
    const now = Date.now() + skew;
    const Age = view && Object.fromEntries(Object.entries(view.Age).map(([id, age]) => [id, age + (now - before) / 1000]));
    update({ offline: true, now, view: view && { ...view, Age: Age! } });
  };

  const announce = (view: View) => {
    const before = latest.current.view?.State.Access;
    const after = view.State.Access;
    if (before?.Prev && !after.Prev && nextStamp(before.Updated) === String(after.Updated)) {
      toast.caution("Zmiany w dostępie nie zostały zatwierdzone na czas.", undefined, "Przywrócono poprzednią konfigurację");
    }
    for (const job of Object.values(view.Status).flatMap((s) => s.Jobs ?? [])) {
      if (!job.Done) moving.current.add(job.ID);
      else if (moving.current.delete(job.ID)) {
        if (job.Error) toast.failure("Przenoszenie nie powiodło się", new Error(job.Text));
        else toast.success(job.Text, undefined, "Przeniesiono instancję");
      }
    }
  };

  const refresh = async () => {
    pending.current?.abort();
    const own = (pending.current = new AbortController());
    const timer = setTimeout(() => own.abort(), 10_000);
    try {
      const session = latest.current.session ?? (await parse<Session>(await request("/api/session", { signal: own.signal })));
      const res = await request("/api/view", { signal: own.signal });
      const view = await parse<View>(res);
      if (pending.current !== own) return;
      // Terminy próby liczy zegar hosta, który może się różnić od zegara przeglądarki.
      const ahead = Date.parse(res.headers.get("Date") ?? "") - Date.now();
      const skew = Math.abs(ahead) > 2000 ? ahead : 0;
      announce(view);
      update({ session, view, skew, now: Date.now() + skew, offline: false });
    } catch (e) {
      if (pending.current === own) lost(e);
    } finally {
      clearTimeout(timer);
      if (pending.current === own) pending.current = undefined;
    }
  };

  useEffect(() => {
    const poll = () => {
      if (!document.hidden && !pending.current && !latest.current.out) void refresh();
    };
    void refresh();
    const timer = setInterval(poll, 3000);
    document.addEventListener("visibilitychange", poll);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", poll);
      pending.current?.abort();
    };
  }, []);

  const send = async <T,>(path: string, body: unknown, done: string) => {
    setBusy(true);
    try {
      const result = await parse<T>(await post(`/api/${path}`, body));
      toast.success(done, undefined, "Gotowe");
      void refresh().finally(() => setBusy(false)); // wynik oddajemy od razu, bo może to być jedyny klucz klienta
      return result;
    } catch (e) {
      if (e instanceof Unauthorized) lost(e);
      else toast.failure("Nie udało się", e);
      setBusy(false);
    }
  };
  const change = (q: PolicyReq, done: string) => send("policy", q, q.Action === "confirm" || q.Action === "revert" ? done : `${done} (na próbę)`);
  const move = async (body: unknown, done: string) => {
    const job = await send<Job>("move", body, done);
    if (job) moving.current.add(job.ID);
  };
  const logout = async () => {
    try {
      await post("/auth/logout");
      pending.current?.abort();
      pending.current = undefined;
      update({ out: true, view: undefined, oidc: true });
    } catch (e) {
      toast.failure("Nie udało się wylogować", e);
    }
  };

  const { view, session, out, offline, expired, oidc } = link;
  if (!view || !session) return out ? <Login oidc={oidc} expired={expired} /> : <Waiting offline={offline} />;
  return <Ctx.Provider value={{ ...value(link, view, session), busy, send, change, move, logout }}>{children}</Ctx.Provider>;
};
