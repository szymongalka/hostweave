// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Input, MainTable, Notification, useToastNotification } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import type { Cert, View } from "./api";
import { message, t } from "./i18n";
import { Icon } from "./Icon";
import { certList, certState, certWaits, labelHelp, save, stale } from "./model";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const stateKind = { active: "ok", "being added": "warn", "being removed": "warn", expired: "bad" } as const;
const day = (seconds: number) => new Date(seconds * 1000).toLocaleDateString("sv"); // 2027-03-26

type Fresh = { name: string; file: Uint8Array<ArrayBuffer>; password: string };

const NewCert = ({ close, create }: { close: () => void; create: (name: string) => Promise<void> }) => {
  const { busy } = useStore();
  const [name, setName] = useState("");
  const [working, setWorking] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setWorking(true);
    await create(name);
    setWorking(false);
  };
  return (
    <Aside title={t("New certificate")} close={close}>
      <form onSubmit={(e) => void submit(e)}>
        <Notification severity="caution">{t("It gives full control over Incus on every host, and so over the hosts themselves.")}</Notification>
        <Input label={t("Name")} type="text" required value={name} onChange={(e) => setName(e.target.value)} help={labelHelp} />
        <Button type="submit" appearance="positive" disabled={busy || working}>
          {t("Create certificate")}
        </Button>
      </form>
    </Aside>
  );
};

const Saved = ({ name, file, password, close }: Fresh & { close: () => void }) => (
  <Aside title={t("Certificate %s", name)} close={close}>
    <Notification severity="caution" title={t("Download now")}>
      {t("The file and the password exist only in this browser. They cannot be recovered after this panel is closed.")}
    </Notification>
    <Button hasIcon onClick={() => save(file, `${name}.p12`, "application/x-pkcs12")}>
      <Icon name="download" />
      <span>{t("Download %s", `${name}.p12`)}</span>
    </Button>
    <Details rows={[[t("Password"), <span className="mono">{password}</span>]]} />
    <p>{t("Import the file into the browser with this password. The certificate will work in the Incus web UI on every host and in this panel.")}</p>
  </Aside>
);

export const Certs = () => {
  const { view, now, send, busy } = useStore();
  const toast = useToastNotification();
  const [query, setQuery] = useState("");
  const [id, setId] = useState<string>();
  const [adding, setAdding] = useState(false);
  const [fresh, setFresh] = useState<Fresh>();
  const [removing, setRemoving] = useState(false);
  const certs = certList(view).map((c) => {
    const state = certState(view, c, now);
    return { ...c, state, waits: state === "expired" ? [] : certWaits(view, c) }; // no host adds an expired one
  });
  const picked = certs.find((c) => c.Fingerprint === id);
  const open = (id?: string, add = false) => {
    setId(id);
    setAdding(add);
    setFresh(undefined);
    setRemoving(false);
  };
  // The agent gets only the certificate, without the key.
  const create = async (name: string) => {
    const code = await import("./cert").catch(() => undefined); // forge is large and rarely needed
    if (!code) {
      toast.failure(t("Failed"), new Error(t("A part of the panel did not load. Reload the page and try again.")));
      return;
    }
    const made = await code.newCert(name).catch(() => undefined);
    if (!made) {
      toast.failure(t("Failed"), new Error(t("This browser cannot create a certificate. Update it or use the TUI.")));
      return;
    }
    const added = (v: View) => certList(v).find((c) => c.Fingerprint === made.fingerprint);
    if (!(await send<Cert>("cert", { Action: "add", Name: name, Data: made.data }, t("Created certificate %s", name), added))) return;
    open();
    setFresh({ name, file: made.file, password: made.password });
  };
  const remove = async (c: Cert) => {
    if (await send("cert", { Action: "remove", Fingerprint: c.Fingerprint }, t("Removed certificate %s", c.Name))) open();
  };
  const status = (c: (typeof certs)[number]) => <State kind={stateKind[c.state]}>{message(c.state)}</State>;
  const waits = (c: (typeof certs)[number]) => c.waits.map((h) => (stale(view, h.ID) ? `${h.Name} (${t("Offline")})` : h.Name)).join(", ") || "—";
  return (
    <>
      <Page
        title={t("Certificates")}
        search={setQuery}
        action={
          <Button appearance="positive" hasIcon onClick={() => open(undefined, true)}>
            <Icon name="plus" />
            <span>{t("Create certificate")}</span>
          </Button>
        }
      >
        <p className="u-text--muted">{t("For logging in to the Incus web UI on all hosts and to this panel.")}</p>
        <MainTable
          responsive
          sortable
          headers={head("Name", "Valid until", "Waiting for", "State")}
          rows={certs
            .filter((c) => c.Name.includes(query.trim().toLowerCase()))
            .map((c) => row(c.Fingerprint, c.Fingerprint === id, () => open(c.Fingerprint), { Name: [c.Name, c.Name], "Valid until": [day(c.Expires), c.Expires], "Waiting for": [waits(c), c.waits.length], State: [status(c), c.state] }))}
          emptyStateMsg={t("No matching certificates")}
        />
      </Page>
      {adding && <NewCert close={() => open()} create={create} />}
      {fresh && <Saved {...fresh} close={() => open()} />}
      {picked && (
        <Aside title={picked.Name} close={() => open()}>
          {!picked.Deleted && (
            <div className="panel-actions">
              <Button appearance="negative" disabled={busy} onClick={() => setRemoving(true)}>
                {t("Remove")}
              </Button>
            </div>
          )}
          <Details rows={[[t("State"), status(picked)], [t("Valid until"), day(picked.Expires)], [t("Waiting for"), waits(picked)], [t("Fingerprint"), <span className="mono">{picked.Fingerprint}</span>]]} />
          {picked.Deleted && <p>{t("These hosts will stop accepting the certificate once they are back.")}</p>}
        </Aside>
      )}
      {picked && removing && (
        <Danger title={t("Remove certificate %s?", picked.Name)} action={t("Remove certificate")} close={() => setRemoving(false)} run={() => void remove(picked)}>
          <p>{t("It will stop working in Incus on all hosts and in the panel. It cannot be added again.")}</p>
        </Danger>
      )}
    </>
  );
};
