// Which language, and a message in it. Pure, so node tests it; the page's
// reactive language is in i18n.svelte.ts.
import { en, type Key } from "../i18n/en.ts";
import { ko } from "../i18n/ko.ts";

export type Lang = "en" | "ko";
export const dicts: Record<Lang, Record<Key, string | ((p: Record<string, string | number>) => string)>> = { en, ko };

/** pickLang: ?lang=, then the one chosen before, then the browser's languages; English otherwise. */
export function pickLang(query: string | null, saved: string | null, browser: readonly string[]): Lang {
  for (const v of [query, saved]) if (v === "ko" || v === "en") return v;
  for (const b of browser) {
    const l = b.toLowerCase();
    if (l.startsWith("ko")) return "ko";
    if (l.startsWith("en")) return "en";
  }
  return "en";
}

/** message: the key in the language, its {placeholders} filled; English when the language lacks it, the key when both do. */
export function message(lang: Lang, key: Key, p: Record<string, string | number> = {}): string {
  const m = dicts[lang][key] ?? dicts.en[key];
  if (m === undefined) return key;
  if (typeof m === "function") return m(p);
  return m.replace(/\{(\w+)\}/g, (all, k) => (k in p ? String(p[k]) : all));
}

/** has: whether a key is in the dictionary (incident kinds come from the server). */
export const has = (key: string): key is Key => key in en;
