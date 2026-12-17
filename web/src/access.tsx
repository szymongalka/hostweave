// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, CheckboxInput, Input, MainTable, Notification, Textarea } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { useLocation } from "react-router-dom";
import { Icon } from "./Icon";
import { adminGroup, clientList, groupNames, groupPlaces, labelHelp, members, places, splitList, userGroups } from "./model";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const placeText = (list: string[]) => <span className="mono wrap">{list.join(", ")}</span>;

const EditUser = ({ user, devices, close }: { user: string; devices: string[]; close: () => void }) => {
  const { policy, change, busy } = useStore();
  const current = userGroups(policy, user);
  const [picked, setPicked] = useState(current);
  const [granting, setGranting] = useState(false);
  const groups = [...picked].sort();
  const save = async () => {
    const done = groups.length ? `Ustawiono grupy użytkownika ${user}: ${groups.join(", ")}` : `Odebrano grupy użytkownikowi ${user}`;
    if (await change({ Action: "user", Name: user, List: groups }, done)) close();
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (groups.includes(adminGroup) && !current.includes(adminGroup)) setGranting(true);
    else void save();
  };
  return (
    <>
      <Aside title={`Użytkownik: ${user}`} close={close}>
        <Details rows={[["Urządzenia", devices.join(", ") || "brak"]]} />
        <form onSubmit={submit}>
          <fieldset>
            <legend className="p-heading--5">Grupy</legend>
            {groupNames(policy).map((g) => (
              <div key={g} className="choice">
                <CheckboxInput label={g} checked={picked.includes(g)} onChange={(e) => setPicked(e.currentTarget.checked ? [...picked, g] : picked.filter((o) => o !== g))} />
                <p className="u-text--muted p-text--small">{g === adminGroup ? "cała sieć" : placeText(groupPlaces(policy, g))}</p>
              </div>
            ))}
          </fieldset>
          {!groups.length && (
            <Notification severity="caution" title="Brak dostępu">
              Bez grup urządzenia tego użytkownika nie połączą się z żadnym miejscem w sieci.
            </Notification>
          )}
          <Button type="submit" appearance="positive" disabled={busy || groups.join() === current.join()}>
            Zapisz na próbę
          </Button>
        </form>
      </Aside>
      {granting && (
        <Danger title={`Nadać grupę ${adminGroup} użytkownikowi ${user}?`} action="Nadaj grupę" close={() => setGranting(false)} run={() => void save()}>
          <p>Wszystkie urządzenia tego użytkownika dostaną dostęp do całej sieci.</p>
        </Danger>
      )}
    </>
  );
};

const EditGroup = ({ group, close }: { group?: string; close: () => void }) => {
  const { policy, change, busy } = useStore();
  const current = group ? groupPlaces(policy, group) : [];
  const users = group ? members(policy, group) : [];
  const [name, setName] = useState(group ?? "");
  const [text, setText] = useState(current.join("\n"));
  const [removing, setRemoving] = useState(false);
  const taken = !group && groupNames(policy).includes(name);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (await change({ Action: "group", Name: name, List: splitList(text) }, `${group ? "Zmieniono" : "Utworzono"} grupę ${name}`)) close();
  };
  const remove = async () => {
    if (await change({ Action: "group-remove", Name: name }, `Usunięto grupę ${name}`)) close();
  };
  return (
    <>
      <Aside title={group ? `Grupa: ${group}` : "Nowa grupa"} close={close}>
        {group && <Details rows={[["Użytkownicy", users.join(", ") || "brak"]]} />}
        <form onSubmit={submit}>
          {!group && <Input label="Nazwa" type="text" required value={name} onChange={(e) => setName(e.target.value)} help={labelHelp} error={taken && `Grupa ${name} już istnieje.`} />}
          <Textarea label="Miejsca" className="mono" rows={5} required spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} help="Po jednym w wierszu. Port jest opcjonalny, np. hosts:22/tcp lub 100.72.1.4:5432." />
          <Details rows={[...places.map(([k, v]): [string, string] => [k, v]), ["100.72.1.4", "adres lub sieć CIDR"]]} />
          <div className="panel-actions">
            <Button type="submit" appearance="positive" disabled={busy || taken || splitList(text).join() === current.join()}>
              Zapisz na próbę
            </Button>
            {group && (
              <Button type="button" appearance="negative" disabled={busy || users.length > 0} onClick={() => setRemoving(true)}>
                Usuń grupę
              </Button>
            )}
          </div>
          {users.length > 0 && <p className="u-text--muted">Aby usunąć grupę, najpierw odbierz ją użytkownikom.</p>}
        </form>
      </Aside>
      {removing && (
        <Danger title={`Usunąć grupę ${group}?`} action="Usuń grupę" close={() => setRemoving(false)} run={remove}>
          <p>Nikt nie korzysta z tej grupy, więc żaden użytkownik nie straci dostępu.</p>
        </Danger>
      )}
    </>
  );
};

type Panel = { user: string } | { group?: string };

export const AccessPage = () => {
  const { view, policy } = useStore();
  const clients = clientList(view);
  const linked = (useLocation().state as { user?: string } | null)?.user;
  const [panel, setPanel] = useState<Panel | undefined>(linked ? { user: linked } : undefined);
  const close = () => setPanel(undefined);

  const users = [...new Set([...Object.keys(policy.Users), ...clients.map((c) => c.User)])].sort();
  const devices = (user: string) => clients.filter((c) => c.User === user).map((c) => c.Name);
  const user = panel && "user" in panel && users.includes(panel.user) ? panel.user : undefined;
  const group = panel && "group" in panel && panel.group && groupNames(policy).includes(panel.group) ? panel.group : undefined;
  const adding = panel && !("user" in panel) && !panel.group;

  return (
    <>
      <Page
        title="Dostęp"
        action={
          <Button appearance="positive" hasIcon onClick={() => setPanel({})}>
            <Icon name="plus" />
            <span>Utwórz grupę</span>
          </Button>
        }
      >
        <p>Grupa określa, z jakimi miejscami w sieci można się łączyć. Przypisana użytkownikowi obejmuje wszystkie jego urządzenia.</p>
        <h2 className="p-heading--5">Użytkownicy</h2>
        <MainTable
          responsive
          headers={head("Użytkownik", "Grupy", "Urządzenia")}
          rows={users.map((u) => {
            const groups = userGroups(policy, u).join(", ");
            return row(u, u === user, () => setPanel({ user: u }), { Użytkownik: [u, u], Grupy: [groups || <State kind="bad">Brak dostępu</State>, groups], Urządzenia: [<span className="wrap">{devices(u).join(", ") || "—"}</span>, devices(u).length] });
          })}
          emptyStateMsg="Brak użytkowników"
        />
        <h2 className="p-heading--5">Grupy</h2>
        <MainTable
          responsive
          headers={head("Grupa", "Miejsca", "Użytkownicy")}
          rows={groupNames(policy).map((g) => {
            const names = members(policy, g).join(", ") || "—";
            if (g === adminGroup) return { key: g, columns: [{ content: g, role: "rowheader", "aria-label": "Grupa" }, { content: "cała sieć (grupa wbudowana)", "aria-label": "Miejsca" }, { content: names, "aria-label": "Użytkownicy" }] };
            return row(g, g === group, () => setPanel({ group: g }), { Grupa: [g, g], Miejsca: [placeText(groupPlaces(policy, g)), g], Użytkownicy: [names, names] });
          })}
        />
      </Page>
      {/* Klucz zawiera zapisany stan, więc po cofnięciu formularz pokazuje obowiązujące wartości. */}
      {user && <EditUser key={`${user} ${userGroups(policy, user)}`} user={user} devices={devices(user)} close={close} />}
      {group && <EditGroup key={`${group} ${groupPlaces(policy, group)}`} group={group} close={close} />}
      {adding && <EditGroup key="nowa" close={close} />}
    </>
  );
};
