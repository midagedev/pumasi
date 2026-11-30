// Numbers as the Overview writes them, the same in both languages.

export const GiB = 2 ** 30;

/** dur: 45s, 6m50s, 2h05m, 3d04h. */
export function dur(sec: number | undefined | null): string {
  let s = Math.max(0, Math.round(sec || 0));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.floor(s / 60) + "m" + String(s % 60).padStart(2, "0") + "s";
  if (s < 86400) return Math.floor(s / 3600) + "h" + String(Math.floor((s % 3600) / 60)).padStart(2, "0") + "m";
  return Math.floor(s / 86400) + "d" + String(Math.floor((s % 86400) / 3600)).padStart(2, "0") + "h";
}

/** gb: memory to a tenth of a GB under 100 GB. */
export function gb(bytes: number | undefined | null): string {
  const g = (bytes || 0) / GiB;
  return (g < 10 ? g.toFixed(1) : String(Math.round(g))) + " GB";
}

/** cores: 0.5, 3.2, 17. */
export function cores(c: number | undefined | null): string {
  const v = c || 0;
  return v < 10 ? v.toFixed(1) : String(Math.round(v));
}

/** secs: the seconds from a to b (ISO times). */
export const secs = (a: string, b: string | number): number =>
  ((typeof b === "number" ? b : new Date(b).getTime()) - new Date(a).getTime()) / 1000;

/** clock: 14:05, or 14:05:09 with seconds, in the page's language. */
export function clock(t: string | number | Date, lang: string, seconds = false): string {
  return new Date(t).toLocaleTimeString(lang === "ko" ? "ko-KR" : "en-GB", { hour: "2-digit", minute: "2-digit", second: seconds ? "2-digit" : undefined, hour12: false });
}

/** real: a time GitHub or the ledger set (not the zero time). */
export const real = (t: string | undefined | null): t is string => !!t && !t.startsWith("0001-");
