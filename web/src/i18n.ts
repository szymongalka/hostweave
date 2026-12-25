// SPDX-License-Identifier: AGPL-3.0-or-later

// The panel shares its Polish catalog with the CLI and the TUI.
import polish from "../../internal/i18n/pl.json";

const catalog: Record<string, string> = polish;
const saved = localStorage.getItem("language");
export const language = saved === "en" || saved === "pl" ? saved : navigator.language.startsWith("pl") ? "pl" : "en";
document.documentElement.lang = language;
export const otherLanguage = language === "pl" ? "en" : "pl";
export const otherLanguageName = language === "pl" ? "English" : "Polski";

export const setLanguage = (l: "en" | "pl") => {
  localStorage.setItem("language", l);
  location.reload();
};

const verb = /%[.0-9]*[a-z]/g;
const fill = (text: string, args: (string | number)[]) => {
  let i = 0;
  return args.length ? text.replace(verb, () => String(args[i++])) : text;
};

export const t = (text: string, ...args: (string | number)[]) => fill((language === "pl" && catalog[text]) || text, args);

const plain = (s: string) => s.replace(verb, "");
const patterns = Object.keys(catalog)
  .filter((k) => plain(k) !== k)
  .sort((a, b) => plain(b).length - plain(a).length || (a < b ? -1 : 1))
  .map((k) => ({ match: new RegExp(`^${k.split(verb).map((p) => p.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("(.+?)")}$`, "s"), polish: catalog[k] }));

// Translates a finished message, such as an error from the agent. Same rules as Text in internal/i18n.
export function message(s: string): string {
  if (language !== "pl" || !s) return s;
  if (Object.hasOwn(catalog, s)) return catalog[s];
  for (const p of patterns) {
    const m = p.match.exec(s);
    // A nested message has spaces; a single word is a name.
    if (m) return fill(p.polish, m.slice(1).map((v) => (v.includes(" ") ? message(v) : v)));
  }
  for (const sep of ["\n", "; ", ": "]) {
    const at = s.indexOf(sep);
    if (at >= 0) return message(s.slice(0, at)) + sep + message(s.slice(at + sep.length));
  }
  return s;
}
