// The page's language: ?lang=ko|en, else the one chosen before, else the
// browser's. The toggle keeps the choice and, when the address names one,
// writes it there too (a host page's frame keeps its ?lang=).
import { pickLang, message, has, type Lang } from "./i18n.ts";
import type { Key } from "../i18n/en.ts";

const saved = (() => { try { return localStorage.getItem("pumasi.lang"); } catch { return null; } })();
export const i18n = $state({ lang: pickLang(new URLSearchParams(location.search).get("lang"), saved, navigator.languages || [navigator.language]) as Lang });

export function t(key: Key, p?: Record<string, string | number>): string {
  return message(i18n.lang, key, p);
}

/** kindName: an incident or finding kind in the page's language, the kind itself when unknown. */
export function kindName(kind: string): string {
  const k = "kind." + kind;
  return has(k) ? t(k) : kind;
}

export function setLang(l: Lang) {
  i18n.lang = l;
  document.documentElement.lang = l;
  try { localStorage.setItem("pumasi.lang", l); } catch { /* this page only */ }
  const q = new URLSearchParams(location.search);
  if (q.has("lang")) { q.set("lang", l); history.replaceState(null, "", "?" + q.toString()); }
}
