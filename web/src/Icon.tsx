// SPDX-License-Identifier: AGPL-3.0-or-later

const files = import.meta.glob<string>(
  "/node_modules/@canonical/ds-assets/icons/{switcher-dashboard,machines,pods,user-group,history,settings,log-out,plus,close,delete,export,certificate,security,download,locked,unlocked,external-link,copy}.svg",
  { query: "?raw", import: "default", eager: true },
);
const icons = Object.fromEntries(Object.entries(files).map(([p, s]) => [p.split("/").pop()!.slice(0, -4), s.replace(/<\?xml.*?\?>/, "")]));

// Treść pochodzi wyłącznie z pakietu ikon dołączanego podczas budowania.
export const Icon = ({ name, className = "" }: { name: string; className?: string }) => (
  <span className={`ico ${className}`} aria-hidden="true" dangerouslySetInnerHTML={{ __html: icons[name] ?? "" }} />
);
