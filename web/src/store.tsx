// SPDX-License-Identifier: AGPL-3.0-or-later

import { useToastNotification } from "@canonical/react-components";
import { createContext, type ReactNode, useContext, useEffect, useRef, useState } from "react";
import { type Client, type Job, parse, type PolicyReq, post, request, type Session, Unauthorized, type View } from "./api";
import { message, t } from "./i18n";
import { Login, Waiting } from "./login";
import { activeHosts, millis, nextStamp, policyAt } from "./model";

type Link = { session?: Session; view?: View; loaded: number; now: number; skew: number; offline: boolean; out: boolean; expired: boolean; oidc: boolean };

const value = (link: Link, view: View, session: Session) => ({
  ...link,
  view,
  session,
  hosts: activeHosts(view),
  ...policyAt(view.State.Access, link.now),
  trialUntil: view.State.Access.Prev && millis(view.State.Access.Until),
  hostName: (id: number) => view.State.Hosts[id]?.Name || "—",
});

export type NewClient = { client: Client; privateKey: string };
export type NewCert = { name: string; file: Uint8Array<ArrayBuffer>; password: string };

type Actions = {
  // New keys exist only in this browser. They are kept here, so that they wait for the user who has gone to another page.
  newClient?: NewClient;
  setNewClient: (made?: NewClient) => void;
  newCert?: NewCert;
  setNewCert: (made?: NewCert) => void;
  busy: boolean;
  // find looks for the result of a request whose answer is lost.
  send: <T>(path: string, body: unknown, done: string, find?: (view: View) => T | undefined) => Promise<T | undefined>;
  change: (q: PolicyReq, done: string) => Promise<unknown>;
  move: (body: unknown, done: string) => Promise<void>;
  logout: () => Promise<void>;
};

const Ctx = createContext<(ReturnType<typeof value> & Actions) | null>(null);
export const useStore = () => useContext(Ctx)!;

export const Store = ({ children }: { children: ReactNode }) => {
  const toast = useToastNotification();
  const [link, setLink] = useState<Link>({ loaded: 0, now: 0, skew: 0, offline: false, out: false, expired: false, oidc: false });
  const [busy, setBusy] = useState(false);
  const [newClient, setNewClient] = useState<NewClient>();
  const [newCert, setNewCert] = useState<NewCert>();
  const latest = useRef(link);
  const pending = useRef<AbortController>(undefined);
  const moving = useRef(new Set<string>());

  const update = (part: Partial<Link>) => {
    latest.current = { ...latest.current, ...part };
    setLink(latest.current);
  };
  const forget = () => { // somebody else may log in
    setNewClient(undefined);
    setNewCert(undefined);
  };
  const lost = (e: unknown) => {
    if (e instanceof Unauthorized) {
      pending.current?.abort(); // a late response must not bring the view back after logout
      pending.current = undefined;
      forget();
      update({ out: true, expired: latest.current.expired || !!latest.current.view, view: undefined, offline: false, oidc: e.oidc ?? latest.current.session?.OIDC ?? false });
      return;
    }
    // Without new data time still passes: hosts become stale and a trial runs out.
    const { view, skew, now: before } = latest.current;
    const now = Date.now() + skew;
    const Age = view && Object.fromEntries(Object.entries(view.Age).map(([id, age]) => [id, age + (now - before) / 1000]));
    update({ offline: true, now, view: view && { ...view, Age: Age! } });
  };

  const announce = (view: View) => {
    const before = latest.current.view?.State.Access;
    const after = view.State.Access;
    if (before?.Prev && !after.Prev && nextStamp(before.Updated) === String(after.Updated)) {
      toast.caution(t("The access changes were not confirmed in time."), undefined, t("Previous configuration restored"));
    }
    for (const job of Object.values(view.Status).flatMap((s) => s.Jobs ?? [])) {
      if (!job.Done) moving.current.add(job.ID);
      else if (moving.current.delete(job.ID)) {
        if (job.Error) toast.failure(t("Move failed"), new Error(message(job.Text)));
        else toast.success(message(job.Text), undefined, t("Instance moved"));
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
      // Trial deadlines follow the clock of the host, which may differ from the clock of the browser.
      const ahead = Date.parse(res.headers.get("Date") ?? "") - Date.now();
      const skew = Math.abs(ahead) > 2000 ? ahead : 0;
      announce(view);
      update({ session, view, skew, loaded: Date.now(), now: Date.now() + skew, offline: false });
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

  const fail = (title: string, e: unknown) => toast.failure(title, new Error(message((e as Error).message)));
  // The answer may be lost although the agent did what was asked, for example when it restarts right after that.
  const search = async <T,>(find: (view: View) => T | undefined) => {
    for (let i = 0; i < 5; i++) {
      try {
        return find(await parse<View>(await request("/api/view", { signal: AbortSignal.timeout(10_000) })));
      } catch (e) {
        if (e instanceof Unauthorized) throw e;
        await new Promise((next) => setTimeout(next, 2000));
      }
    }
  };
  const send = async <T,>(path: string, body: unknown, done: string, find?: (view: View) => T | undefined) => {
    setBusy(true);
    try {
      const result = await post(`/api/${path}`, body)
        .then(parse<T>)
        .catch(async (e) => {
          const found = find && !(e instanceof Unauthorized) && (await search(find));
          if (!found) throw e;
          return found;
        });
      toast.success(done, undefined, t("Done"));
      void refresh().finally(() => setBusy(false)); // return the result at once, it may be the only key of the client
      return result;
    } catch (e) {
      if (e instanceof Unauthorized) lost(e);
      else fail(t("Failed"), e);
      setBusy(false);
    }
  };
  const change = (q: PolicyReq, done: string) => send("policy", q, q.Action === "confirm" || q.Action === "revert" ? done : t("%s (on trial)", done));
  const move = async (body: unknown, done: string) => {
    const job = await send<Job>("move", body, done);
    if (job) moving.current.add(job.ID);
  };
  const logout = async () => {
    try {
      await post("/auth/logout");
      pending.current?.abort();
      pending.current = undefined;
      forget();
      update({ out: true, view: undefined, oidc: true });
    } catch (e) {
      fail(t("Logout failed"), e);
    }
  };

  const { view, session, out, offline, expired, oidc } = link;
  if (!view || !session) return out ? <Login oidc={oidc} expired={expired} /> : <Waiting offline={offline} />;
  return <Ctx.Provider value={{ ...value(link, view, session), busy, newClient, setNewClient, newCert, setNewCert, send, change, move, logout }}>{children}</Ctx.Provider>;
};
