// The job timeline: each finished job a bar from its start to its end, in
// lanes per host so that bars never overlap; and the 24-hour spans of the
// problems, one row per kind.
import type { FinishedJob, Incident } from "./types.ts";
import { real } from "./format.ts";

export interface Bar { job: FinishedJob; from: number; to: number; lane: number }
export interface HostLanes { host: string; lanes: number; bars: Bar[] }

/** lanes: per host, the jobs that ran inside [t0, t1], each in the first lane free at its start. */
export function lanes(jobs: FinishedJob[], t0: number, t1: number): HostLanes[] {
  const byHost = new Map<string, Bar[]>();
  const ran = jobs
    .filter((j) => real(j.startedAt) && real(j.finishedAt))
    .map((j) => ({ job: j, from: new Date(j.startedAt!).getTime(), to: new Date(j.finishedAt!).getTime(), lane: 0 }))
    .filter((b) => b.to >= t0 && b.from <= t1)
    .sort((a, b) => a.from - b.from);
  for (const b of ran) {
    const list = byHost.get(b.job.host) || [];
    const ends: number[] = [];
    for (const o of list) ends[o.lane] = Math.max(ends[o.lane] || 0, o.to);
    let lane = 0;
    while (ends[lane] !== undefined && ends[lane] > b.from) lane++;
    b.lane = lane;
    list.push(b);
    byHost.set(b.job.host, list);
  }
  return [...byHost.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([host, bars]) => ({ host, bars, lanes: 1 + Math.max(0, ...bars.map((x) => x.lane)) }));
}

export interface Span { from: number; to: number; open: boolean; inc: Incident }
export interface KindRow { kind: string; spans: Span[]; open: boolean; count: number }

/** problemRows: the problems of the last day by kind; a span still open runs to now. */
export function problemRows(open: Incident[], recent: Incident[], now: number, day = 86400000): KindRow[] {
  const rows = new Map<string, KindRow>();
  const seen = new Set<string>();
  for (const [inc, isOpen] of [...open.map((i) => [i, true] as const), ...recent.map((i) => [i, false] as const)]) {
    const id = inc.key + "@" + inc.openedAt;
    if (seen.has(id)) continue;
    seen.add(id);
    const from = new Date(inc.openedAt).getTime();
    const to = isOpen || !real(inc.resolvedAt) ? now : new Date(inc.resolvedAt!).getTime();
    if (to < now - day) continue;
    const r = rows.get(inc.kind) || { kind: inc.kind, spans: [], open: false, count: 0 };
    r.spans.push({ from: Math.max(from, now - day), to, open: isOpen, inc });
    r.open ||= isOpen;
    r.count++;
    rows.set(inc.kind, r);
  }
  return [...rows.values()].sort((a, b) => Number(b.open) - Number(a.open) || b.count - a.count || a.kind.localeCompare(b.kind));
}
