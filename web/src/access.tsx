// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, CheckboxInput, Input, MainTable, Notification, Textarea } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { useLocation } from "react-router-dom";
import { t } from "./i18n";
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
    const done = groups.length ? t("Set the groups of user %s: %s", user, groups.join(", ")) : t("Removed all groups of user %s", user);
    if (await change({ Action: "user", Name: user, List: groups }, done)) close();
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (groups.includes(adminGroup) && !current.includes(adminGroup)) setGranting(true);
    else void save();
  };
  return (
    <>
      <Aside title={t("User: %s", user)} close={close}>
        <Details rows={[[t("Devices"), devices.join(", ") || t("none")]]} />
        <form onSubmit={submit}>
          <fieldset>
            <legend className="p-heading--5">{t("Groups")}</legend>
            {groupNames(policy).map((g) => (
              <div key={g} className="choice">
                <CheckboxInput label={g} checked={picked.includes(g)} onChange={(e) => setPicked(e.currentTarget.checked ? [...picked, g] : picked.filter((o) => o !== g))} />
                <p className="u-text--muted p-text--small">{g === adminGroup ? t("whole network") : placeText(groupPlaces(policy, g))}</p>
              </div>
            ))}
          </fieldset>
          {!groups.length && (
            <Notification severity="caution" title={t("No access")}>
              {t("Without groups the devices of this user cannot connect to anything in the network.")}
            </Notification>
          )}
          <Button type="submit" appearance="positive" disabled={busy || groups.join() === current.join()}>
            {t("Save on trial")}
          </Button>
        </form>
      </Aside>
      {granting && (
        <Danger title={t("Give the group %s to user %s?", adminGroup, user)} action={t("Give the group")} close={() => setGranting(false)} run={() => void save()}>
          <p>{t("All devices of this user will get access to the whole network.")}</p>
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
    if (await change({ Action: "group", Name: name, List: splitList(text) }, group ? t("Changed group %s", name) : t("Created group %s", name))) close();
  };
  const remove = async () => {
    if (await change({ Action: "group-remove", Name: name }, t("Removed group %s", name))) close();
  };
  return (
    <>
      <Aside title={group ? t("Group: %s", group) : t("New group")} close={close}>
        {group && <Details rows={[[t("Users"), users.join(", ") || t("none")]]} />}
        <form onSubmit={submit}>
          {!group && <Input label={t("Name")} type="text" required value={name} onChange={(e) => setName(e.target.value)} help={labelHelp} error={taken && t("Group %s already exists.", name)} />}
          <Textarea label={t("Targets")} className="mono" rows={5} required spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} help={t("One per line. The port is optional, e.g. hosts:22/tcp or 100.72.1.4:5432.")} />
          <Details rows={[...places.map(([k, v]): [string, string] => [k, v]), ["100.72.1.4", t("address or CIDR network")]]} />
          <div className="panel-actions">
            <Button type="submit" appearance="positive" disabled={busy || taken || splitList(text).join() === current.join()}>
              {t("Save on trial")}
            </Button>
            {group && (
              <Button type="button" appearance="negative" disabled={busy || users.length > 0} onClick={() => setRemoving(true)}>
                {t("Remove group")}
              </Button>
            )}
          </div>
          {users.length > 0 && <p className="u-text--muted">{t("To remove the group, first take it away from its users.")}</p>}
        </form>
      </Aside>
      {removing && (
        <Danger title={t("Remove group %s?", group!)} action={t("Remove group")} close={() => setRemoving(false)} run={remove}>
          <p>{t("Nobody uses this group, so no user will lose access.")}</p>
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
        title={t("Access")}
        action={
          <Button appearance="positive" hasIcon onClick={() => setPanel({})}>
            <Icon name="plus" />
            <span>{t("Create group")}</span>
          </Button>
        }
      >
        <p>{t("A group defines which targets in the network can be reached. Assigned to a user, it covers all their devices.")}</p>
        <h2 className="p-heading--5">{t("Users")}</h2>
        <MainTable
          responsive
          headers={head("User", "Groups", "Devices")}
          rows={users.map((u) => {
            const groups = userGroups(policy, u).join(", ");
            return row(u, u === user, () => setPanel({ user: u }), { User: [u, u], Groups: [groups || <State kind="bad">{t("No access")}</State>, groups], Devices: [<span className="wrap">{devices(u).join(", ") || "—"}</span>, devices(u).length] });
          })}
          emptyStateMsg={t("No users")}
        />
        <h2 className="p-heading--5">{t("Groups")}</h2>
        <MainTable
          responsive
          headers={head("Group", "Targets", "Users")}
          rows={groupNames(policy).map((g) => {
            const names = members(policy, g).join(", ") || "—";
            if (g === adminGroup) return { key: g, columns: [{ content: g, role: "rowheader", "aria-label": t("Group") }, { content: t("whole network (built-in group)"), "aria-label": t("Targets") }, { content: names, "aria-label": t("Users") }] };
            return row(g, g === group, () => setPanel({ group: g }), { Group: [g, g], Targets: [placeText(groupPlaces(policy, g)), g], Users: [names, names] });
          })}
        />
      </Page>
      {/* The key contains the saved state, so after a revert the form shows the current values. */}
      {user && <EditUser key={`${user} ${userGroups(policy, user)}`} user={user} devices={devices(user)} close={close} />}
      {group && <EditGroup key={`${group} ${groupPlaces(policy, group)}`} group={group} close={close} />}
      {adding && <EditGroup key="new" close={close} />}
    </>
  );
};
