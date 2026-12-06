// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, CheckboxInput, Input, MainTable, Modal, Notification, Textarea } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { useLocation } from "react-router-dom";
import { labelHelp, labelRE, splitList } from "./data";
import { Icon } from "./Icon";
import { adminGroup, groupNames, groupPlaces, members, normTargets, places, setKey, userGroups } from "./policy";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const placeText = (list: string[]) => <span className="mono wrap">{list.join(", ")}</span>;

const EditUser = ({ user, devices, close }: { user: string; devices: string[]; close: () => void }) => {
  const { policy, change } = useStore();
  const current = userGroups(policy, user);
  const [picked, setPicked] = useState(current);
  const [granting, setGranting] = useState(false);
  const groups = [...picked].sort();
  const save = () => {
    change(groups.length ? `Ustawiono grupy użytkownika ${user}: ${groups.join(", ")}` : `Odebrano grupy użytkownikowi ${user}`, (p) => ({ ...p, users: setKey(p.users, user, groups) }));
    close();
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (groups.includes(adminGroup) && !current.includes(adminGroup)) setGranting(true);
    else save();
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
          <Button type="submit" appearance="positive" disabled={groups.join() === current.join()}>
            Zapisz na próbę
          </Button>
        </form>
      </Aside>
      {granting && <Danger title={`Nadać grupę ${adminGroup} użytkownikowi ${user}?`} text="Wszystkie urządzenia tego użytkownika dostaną dostęp do całej sieci." action="Nadaj grupę" close={() => setGranting(false)} run={save} />}
    </>
  );
};

const EditGroup = ({ group, close }: { group?: string; close: () => void }) => {
  const { policy, change } = useStore();
  const current = group ? groupPlaces(policy, group) : [];
  const users = group ? members(policy, group) : [];
  const [name, setName] = useState(group ?? "");
  const [text, setText] = useState(current.join("\n"));
  const [tried, setTried] = useState(false);
  const [removing, setRemoving] = useState(false);
  const { targets, error } = normTargets(splitList(text));
  const nameError = group ? undefined : name === adminGroup ? `Grupa ${adminGroup} jest wbudowana.` : !labelRE.test(name) ? labelHelp : groupNames(policy).includes(name) ? `Grupa ${name} już istnieje.` : undefined;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (nameError || error) return;
    change(`${group ? "Zmieniono" : "Utworzono"} grupę ${name}: ${targets.join(", ")}`, (p) => ({ ...p, groups: setKey(p.groups, name, targets) }));
    close();
  };
  const remove = () => {
    change(`Usunięto grupę ${name}`, (p) => ({ ...p, groups: setKey(p.groups, name, []) }));
    close();
  };
  return (
    <>
      <Aside title={group ? `Grupa: ${group}` : "Nowa grupa"} close={close}>
        {group && <Details rows={[["Użytkownicy", users.join(", ") || "brak"]]} />}
        <form onSubmit={submit} noValidate>
          {!group && <Input label="Nazwa" type="text" required value={name} onChange={(e) => setName(e.target.value)} error={tried && nameError} />}
          <Textarea label="Miejsca" className="mono" rows={5} required spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} help="Po jednym w wierszu. Port jest opcjonalny, np. hosts:22/tcp lub 100.72.1.4:5432." error={tried && error} />
          <Details rows={[...places.map(([k, v]): [string, string] => [k, v]), ["100.72.1.4", "adres lub sieć CIDR"]]} />
          <div className="panel-actions">
            <Button type="submit" appearance="positive" disabled={!!group && !error && targets.join() === current.join()}>
              Zapisz na próbę
            </Button>
            {group && (
              <Button type="button" appearance="negative" disabled={users.length > 0} onClick={() => setRemoving(true)}>
                Usuń grupę
              </Button>
            )}
          </div>
          {users.length > 0 && <p className="u-text--muted">Aby usunąć grupę, najpierw odbierz ją użytkownikom.</p>}
        </form>
      </Aside>
      {removing && (
        <Modal
          close={() => setRemoving(false)}
          title={`Usunąć grupę ${name}?`}
          buttonRow={
            <>
              <Button onClick={() => setRemoving(false)}>Anuluj</Button>
              <Button appearance="negative" onClick={remove}>
                Usuń grupę
              </Button>
            </>
          }
        >
          <p>Nikt nie korzysta z tej grupy, więc żaden użytkownik nie straci dostępu.</p>
        </Modal>
      )}
    </>
  );
};

type Panel = { user: string } | { group?: string };

export const AccessPage = () => {
  const { policy, clients } = useStore();
  const linked = (useLocation().state as { user?: string } | null)?.user;
  const [panel, setPanel] = useState<Panel | undefined>(linked ? { user: linked } : undefined);
  const close = () => setPanel(undefined);

  const users = [...new Set([...Object.keys(policy.users), ...clients.map((c) => c.user)])].sort();
  const devices = (user: string) => clients.filter((c) => c.user === user).map((c) => c.name);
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
