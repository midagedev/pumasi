// Pieces the panels share: the colors of what holds a host, ordinal places.
import type { Lang } from "../lib/i18n.ts";

export const ZC = { held: "var(--held)", kept: "var(--kept)", give: "var(--give)", free: "var(--freec)", others: "var(--others)" };

/** ordinal: 1st, 2nd … in English; 1번째 … in Korean; "-" for none. */
export function ordinal(n: number | undefined | null, lang: Lang): string {
  if (!n) return "-";
  if (lang === "ko") return n + "번째";
  return n + (n % 100 >= 11 && n % 100 <= 13 ? "th" : ["th", "st", "nd", "rd"][n % 10] || "th");
}

import { t } from "../lib/i18n.svelte.ts";
import type { Key } from "../i18n/en.ts";
import { attentionCounts } from "../lib/derive.ts";
/** hostWord: hostLoad's word for a host (ok, busy, full, 3 ready, offline …) in the page's language. */
export function hostWord(w: string): string {
  const m = /^(\d+) ready$/.exec(w);
  if (m) return t("hw.ready", { n: +m[1] });
  const k = ("hw." + w.replace(/ /g, "")) as Key;
  return t(k) === k ? w : t(k);
}

/** resWord: a finished job's result in the page's language (out of memory first). */
export function resWord(r: string | undefined, oom?: number): string {
  if ((oom || 0) > 0) return t("res.oom");
  if (r === "succeeded" || r === "failed" || r === "canceled") return t(("res." + r) as Key);
  return r || "-";
}
/** runnerWord: a runner's state (busy, idle, starting) in the page's language. */
export function runnerWord(st: string): string {
  return st === "busy" || st === "idle" || st === "starting" ? t(("rs." + st) as Key) : st;
}
/** attention: how many problems, waiting classes and notes the findings hold. */
export function attention(findings: { level: string }[]): string {
  const c = attentionCounts(findings);
  return [c.problems ? t("att.problems", { n: c.problems }) : "", c.waiting ? t("att.waiting", { n: c.waiting }) : "", c.notes ? t("att.notes", { n: c.notes }) : ""].filter(Boolean).join(" · ");
}
