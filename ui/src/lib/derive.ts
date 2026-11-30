// What the views work out from the state, the same for all of them: the
// waiting jobs in line order, which job a panel means, the CI watch's rows.
// Pure: node tests it (test/derive.test.ts).
/* eslint-disable @typescript-eslint/no-explicit-any */
import { plainReason, parseReason, ago, shownRatio, stepOf, GiB, aheadMay, orList, gb } from "../legacy/util.js";
import { classesOf } from "../legacy/world.js";
import type { State, WaitingJob, Incident, FinishedJob, UntakenJob } from "./types.ts";

/** jobKey: pumasi's id first; it stays the same when GitHub's id of the job becomes known. */
export const jobKey = (j: { id?: string; githubJobId?: number; class?: string; runId?: number; job?: string }) =>
  j.id ? "i:" + j.id : j.githubJobId ? "g:" + j.githubJobId : "r:" + j.class + "|" + j.runId + "|" + j.job;

export type Row = WaitingJob & { _go: boolean; _front?: Row };
/** waitRows: the waiting jobs in line order, each marked go when a runner is
 * already being started for it. Placement defers a class's jobs as a count
 * (waiting[].jobs); the rest of its open jobs, the first in line, are starting. */
export function waitRows(s: State): Row[] {
  const jobs = (s.waitingJobs || []).slice().sort((a, b) => (a.position || 0) - (b.position || 0));
  const deferred = new Map((s.waiting || []).map((w) => [w.class, w.jobs]));
  const seen = new Map<string, number>();
  const total = new Map<string, number>();
  for (const j of jobs) total.set(j.class, (total.get(j.class) || 0) + 1);
  const rows: Row[] = jobs.map((j) => {
    const k = (seen.get(j.class) || 0) + 1;
    seen.set(j.class, k);
    return { ...j, _go: k <= (total.get(j.class) || 0) - (deferred.get(j.class) || 0) };
  });
  return rows.map((j) => ({ ...j, _front: rows.find((x) => x.class === j.class && !x._go) }));
}

/** whyText: why a waiting job waits; the jobs behind a class's next job say so instead of repeating its size. */
export function whyText(j: Row): { behind?: string; cls?: string; go?: boolean; text?: string } {
  if (j._go) return { go: true };
  if (j._front && jobKey(j._front) !== jobKey(j) && j.reason === j._front.reason) return { behind: j._front.job || "", cls: j.class };
  return { text: plainReason(j.reason) };
}

export function waitCounts(s: State) {
  const waiting = (s.waiting || []).reduce((a, w) => a + w.jobs, 0);
  return { waiting, starting: Math.max(0, (s.waitingJobs || []).length - waiting) };
}

export type Sel = { kind: "host" | "class" | "runner" | "job" | "done" | "explain" | "priority" | "mode"; id?: string; expedite?: boolean };

/** subjectOf: what an incident is about, as a selection. */
export function subjectOf(i: Incident, s: State, jobs: FinishedJob[]): Sel | null {
  if (s.hosts.some((h) => h.name === i.subject)) return { kind: "host", id: i.subject };
  if (s.runners.some((r) => r.name === i.subject)) return { kind: "runner", id: i.subject };
  if (jobs.some((j) => j.runner === i.subject)) return { kind: "done", id: "s:" + i.subject };
  if (classesOf(s).some((c: any) => c.name === i.subject)) return { kind: "class", id: i.subject };
  return null;
}

/** resolve: a selection as a deep link may name it (a job by GitHub's id, its run, its name) made exact. */
export function resolve(sel: Sel, s: State, jobs: FinishedJob[]): Sel {
  if (sel.kind !== "job" || !sel.id) return sel;
  const id = sel.id;
  const j = (s.waitingJobs || []).find((x) => jobKey(x) === id || x.id === id || String(x.githubJobId) === id || String(x.runId) === id || x.job === id);
  if (j) return { kind: "job", id: jobKey(j), expedite: sel.expedite };
  const r = s.runners.find((x) => x.job === id);
  if (r) return { kind: "runner", id: r.name };
  const d = jobs.find((x) => x.job === id || String(x.runId) === id);
  if (d) return { kind: "done", id: "s:" + d.runner };
  return sel;
}

/** runURL: a waiting job's run on GitHub, when the controller's url is a repository's. */
export function runURL(j: { runId?: number }, s: State): string {
  const u = s.url || "";
  return j.runId && /^https:\/\/github\.com\/[^/]+\/[^/]+$/.test(u) ? `${u}/actions/runs/${j.runId}` : "";
}

/** jobRef: what names a waiting job to the controller: pumasi's id, else GitHub's job id, else its run's URL with its name. */
export function jobRef(j: WaitingJob, s: State): { body: Record<string, unknown>; query: string; cli: string } | null {
  if (j.id) return { body: { job: j.id }, query: j.id, cli: j.id };
  if (j.githubJobId) return { body: { job: j.githubJobId }, query: String(j.githubJobId), cli: String(j.githubJobId) };
  const run = runURL(j, s);
  if (run && j.job) return { body: { job: run, name: j.job }, query: "", cli: `'${run}' --name '${j.job}'` };
  return null;
}

/** prioRow: the priority line's row for a waiting job. */
export function prioRow(j: WaitingJob, prio: any): any {
  const pl: any[] = (prio && prio.line) || [];
  return (j.id && pl.find((x) => x.job === j.id)) || (j.githubJobId && pl.find((x) => x.githubJobId === j.githubJobId)) || pl.find((x) => x.name === j.job && x.class === j.class && x.runId === j.runId) || null;
}

/** jobOfRow: the waiting job a row of the priority API (or of the state) names; the surest name first. */
export function jobOfRow(r: any, s: State): WaitingJob | undefined {
  const ws = s.waitingJobs || [];
  return r._j || (r.job && ws.find((x) => x.id === r.job)) || (r.githubJobId && ws.find((x) => x.githubJobId === r.githubJobId)) ||
    (r.runId && ws.find((x) => x.job === r.name && x.class === r.class && x.runId === r.runId)) || ws.find((x) => x.job === r.name && x.class === r.class);
}

/** behindOf: in the priority line, a row behind its class's next job, short of the same room, waits for that one. */
export function lineWhy(rows: any[]): Map<any, { behind?: string; cls?: string; text?: string }> {
  const front: Record<string, any> = {};
  const out = new Map();
  for (const r of rows) {
    const lack = parseReason(r.waitingFor);
    const f = front[r.class] || (lack ? (front[r.class] = r) : null);
    if (f && f !== r && lack && r.waitingFor === f.waitingFor) out.set(r, { behind: f.name || "", cls: r.class });
    else out.set(r, { text: r.waitingFor ? plainReason(r.waitingFor) : "" });
  }
  return out;
}

/** pressures: a host's PSI (cpu, memory, disk io), each with the line at which it gets no new runners (0 = none). */
export const pressures = (h: any, lim: any = {}) =>
  ([["cpu", h.cpuPressure, lim.psiCpu], ["mem", h.memPressure, lim.psiMemory], ["io", h.ioPressure, lim.psiIo]] as [string, number | null | undefined, number | undefined][])
    .filter(([, v]) => v !== null && v !== undefined).map(([k, v, at]) => ({ k, v: v as number, at: at || 0 }));
/** nearest: the pressure nearest its line, for one cell ("io 21% / 50%"). */
export const nearest = (ps: { k: string; v: number; at: number }[]) => {
  const p = ps.filter((x) => x.at).sort((a, b) => b.v / b.at - a.v / a.at)[0] || ps[0];
  return p ? `${p.k} ${p.v.toFixed(0)}%` + (p.at ? ` / ${p.at}%` : "") : "-";
};
/** short: cores to a tenth below 10. */
export const short = (v: number) => (v >= 9.95 || v < 0.05 ? String(Math.round(v)) : (+v).toFixed(1));
export const pctText = (r: number) => (isNaN(r) ? "-" : (r >= 0 ? "+" : "−") + Math.round(Math.abs(r) * 100) + "%");
const ciGB = (b: number) => { const g = (b || 0) / GiB; return (g < 100 ? g.toFixed(1) : String(Math.round(g))) + " GB"; };

export type CIItem = { kind: "slower" | "faster" | "bigger" | "smaller" | "growing"; job: string; metric: string; ratio: number; from: string; to: string; pr?: number; likely?: number; likelyURL?: string; sha?: string; prURL?: string; shaURL?: string; step?: string; also?: string[]; at?: string; days?: number };
/** ciModel: from /api/trend and /api/forecast and the ci-* problems: what got slower or faster and since which commit, what grows, the limits crossed, when the cores fill. */
export function ciModel(t: any, f: any, s: State | null) {
  if (!t && !f) return null;
  const groups = new Map<string, any[]>();
  const rank = (c: any) => ({ time: 0, memory: 1, cpu: 2 } as Record<string, number>)[c.metric] ?? 3;
  for (const c of (t && t.changes) || []) {
    if (c.holds === false) continue;
    const k = c.repo + "|" + c.workflow + "|" + c.job + "|" + ((c.first && c.first.sha) || c.pr || "");
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k)!.push(c);
  }
  const rows = [...groups.values()].map((g) => { g.sort((a, b) => rank(a) - rank(b)); return { c: g[0], also: g.slice(1) }; });
  const items: CIItem[] = rows.map(({ c, also }) => {
    const up = c.ratio > 0;
    const kind = c.metric === "memory" ? (up ? "bigger" : "smaller") : up ? "slower" : "faster";
    const fmt = c.metric === "memory" ? ciGB : c.metric === "cpu" ? (v: number) => Math.round(v) + " cpu·s" : (v: number) => ago(v);
    const repo = "https://github.com/" + c.repo;
    const sha = (c.first && c.first.sha) || "";
    const pr = c.pr || (c.first && c.first.pr) || 0;
    const likely = !pr && (c.suspects || []).length === 1 ? c.suspects[0] : 0;
    const step = stepOf(c);
    return { kind, job: c.job, metric: c.metric, ratio: shownRatio(c.metric, c.before, c.after), from: fmt(c.before), to: fmt(c.after), pr, likely, likelyURL: likely ? `${repo}/pull/${likely}` : "", sha, prURL: pr ? `${repo}/pull/${pr}` : "", shaURL: sha ? `${repo}/commit/${sha}` : "",
      step: step && c.metric === "time" ? `${step.name} ${ago(step.before)} → ${ago(step.after)}` : "", also: also.map((a) => `${a.metric} ${pctText(shownRatio(a.metric, a.before, a.after))}`), at: c.first && c.first.at };
  });
  for (const g of (t && t.creeping) || []) items.push({ kind: "growing", job: g.job, metric: "time", ratio: shownRatio("time", g.from, g.to), from: ago(g.from), to: ago(g.to), days: g.days });
  const order = { slower: 0, bigger: 1, growing: 2, faster: 3, smaller: 4 };
  items.sort((a, b) => order[a.kind] - order[b.kind] || Math.abs(b.ratio) - Math.abs(a.ratio));
  const alarms = ((s && s.incidents) || []).filter((i) => /^ci-/.test(i.kind));
  const fill = f && f.fullIn > 0 && isFinite(f.fullIn) ? { weeks: Math.round(f.fullIn), soon: f.fullSoon && f.fullLate ? Math.round(f.fullSoon) : 0, late: f.fullSoon && f.fullLate ? Math.round(f.fullLate) : 0 } : null;
  const flat = !!(f && f.growth <= 0 && !fill);
  const growth = f && f.fitted ? { pct: Math.round(f.growth * 100), used: f.cores ? Math.round(f.load * f.cores) : 0, cores: f.cores ? Math.round(f.cores) : 0, lent: !!f.lent } : null;
  return { items, alarms, fill, flat, growth };
}
export type CI = NonNullable<ReturnType<typeof ciModel>>;

/** expressOf: the expedited job that has room kept for it, and where (the map draws its room pink). */
export function expressOf(p: any, s: State, expressRow: (p: any) => any) {
  if (!p || !p.line) return null;
  const e = expressRow(p);
  if (!e) return null;
  const host = s.hosts.find((h) => e.waitingFor && e.waitingFor.includes(h.name));
  return host ? { host: host.name, name: e.name, class: e.class } : { name: e.name, class: e.class };
}

/** aheadText: what a runner started ahead may get, in a sentence (English, like the controller's own text).
 * It names the jobs expected, not one: GitHub hands the class's next job to
 * whichever of its runners listens, so it runs the job it gets. */
export function aheadText(r: any, held: number, s: State): string {
  const M: any = aheadMay(s.runners, r, s.waitingJobs), one = M.expected.length === 1;
  const after = orList(M.after) || "another job";
  return `Started ahead: ${orList(M.expected)} ${one ? "needs" : "need"} ${after} (the workflow's needs:), so GitHub asks for ${one ? "its runner" : "their runners"} only once that one ends. `
    + `This one was started as it was about to end, to be up when ${one ? "the job comes" : "they come"} instead of after. `
    + (M.waiting.length ? `${orList(M.waiting)}, of its class, already ${M.waiting.length === 1 ? "waits" : "wait"} and GitHub hands the oldest first. ` : "")
    + (M.jobs.length > 1 ? `It gets whichever of ${M.jobs.length === 2 ? "the two" : "them"} GitHub hands it first: GitHub gives a class's next job to whichever of its runners listens. ` : "")
    + `It holds ${gb(held)}, the largest job expected when it started; if no job comes it goes at the idle timeout.`;
}

/** attentionCounts: how many findings are problems, classes waiting and notes (the List's heading counts them). */
export function attentionCounts(findings: { level: string }[]): { problems: number; waiting: number; notes: number } {
  const k = (l: string) => (findings || []).filter((f) => f.level === l).length;
  return { problems: k("problem"), waiting: k("wait"), notes: k("note") };
}

/** untakenGroups: the jobs waiting at GitHub, by the first class they may come to, oldest group first. */
export function untakenGroups(s: { untaken?: UntakenJob[] }): { cls: string; js: UntakenJob[]; longest: number; classes: string[] }[] {
  const m = new Map<string, UntakenJob[]>();
  for (const j of s.untaken || []) m.set(j.class, [...(m.get(j.class) || []), j]);
  return [...m.entries()]
    .map(([cls, js]) => ({ cls, js, longest: Math.max(0, ...js.map((j) => j.waitedSeconds || 0)), classes: [...new Set(js.flatMap((j) => (j.classes && j.classes.length ? j.classes : [j.class])))] }))
    .sort((a, b) => b.longest - a.longest);
}

/** jobURL: a job on GitHub, from its repository, run and job id ("" when one is missing). */
export const jobURL = (j: { repo?: string; runId?: number; githubJobId?: number }): string =>
  j.repo && j.runId ? `https://github.com/${j.repo}/actions/runs/${j.runId}` + (j.githubJobId ? `/job/${j.githubJobId}` : "") : "";
