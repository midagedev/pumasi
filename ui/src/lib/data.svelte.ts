// The controller's JSON, read on a timer and kept here for every view.
// Only the APIs the controller lists in /api/state's "api" are asked for: a
// missing route would be an error in the console on every read, and an older
// controller has fewer (no priority, no explain, no lines).
import type { State, FinishedJob, Series, LinesView, Finding } from "./types.ts";
import { setLive } from "../legacy/util.js";

// where the API is: index.html says, relative to this page
const meta = document.querySelector('meta[name="pumasi-api"]')?.getAttribute("content") || "api/";
export const API = new URL(meta, location.href).pathname;
/** base: the page's address without its query, for the curl lines the panels show. */
export const base = location.origin + location.pathname.replace(/[^/]*$/, "");
export const apiURL = location.origin + API;

const params = new URLSearchParams(location.search);
// a demo pinned with ?at= is asked about that moment, and runs on from it
const at0 = params.get("at") !== null ? Number(params.get("at")) : null;
const t0 = performance.now();
export const atNow = (): number | null => (at0 === null ? null : at0 + (performance.now() - t0) / 1000);
(window as unknown as { __pumasiAt: () => number | null }).__pumasiAt = atNow;
export function atParam(sep: string): string {
  const at = atNow();
  return at === null ? "" : sep + "at=" + at.toFixed(0);
}
// ?stress=n: the same plant with n times the runners and waiting jobs, to measure the map's frame
const stress = Math.max(0, Math.min(20, Number(params.get("stress")) || 0));

/* eslint-disable @typescript-eslint/no-explicit-any */
export const data = $state({
  state: null as State | null,
  jobs: [] as FinishedJob[],
  series: null as Series | null,
  lines: null as LinesView | null,
  findings: [] as Finding[],
  prio: null as any,
  prioMissing: false,
  trend: null as any,
  forecast: null as any,
  explainText: "",
  lastOK: 0,
  error: "",
  /** reads: how many reads of the state went through (the map redraws on each) */
  reads: 0,
});

/** want: what the page shows now, so the reads it does not need are not made.
 * ci: the CI watch is on screen (the map's box, the list's section); the
 * trend is a few hundred KB, so it is read only then, and once a minute. */
export const want = $state({ lines: true, explainText: false, ci: false });

export async function get<T>(path: string): Promise<T> {
  const r = await fetch(API + path + atParam(path.includes("?") ? "&" : "?"), { cache: "no-store" });
  if (!r.ok) {
    const e = new Error(path + " " + r.status) as Error & { status: number };
    e.status = r.status;
    throw e;
  }
  return r.json() as Promise<T>;
}

export const has = (name: string) => (data.state?.api || []).includes(name);

let prioCheck = 0;
let busy = false;
export async function refresh() {
  if (busy) return;
  busy = true;
  try {
    const [state0, jobs] = await Promise.all([get<State>("state"), get<FinishedJob[]>("jobs")]);
    const state = stress ? multiply(state0, stress) : state0;
    const api = state.api || [];
    const findings = api.includes("explain") ? get<{ findings: Finding[] }>("explain?format=json").then((x) => x.findings || []).catch(() => data.findings) : Promise.resolve([] as Finding[]);
    // only a controller that lists the priority API is asked for it
    let prio: Promise<any> | null = null;
    if (api.includes("priority") && (!data.prioMissing || Date.now() - prioCheck > 60000)) {
      prioCheck = Date.now();
      prio = get<any>("priority").then((x) => { data.prioMissing = false; return x; }).catch((e) => { if (e.status === 404 || e.status === 405) data.prioMissing = true; return null; });
    } else if (!api.includes("priority")) data.prioMissing = true;
    const text = api.includes("explain") && want.explainText ? fetch(API + "explain" + atParam("?")).then((r) => (r.ok ? r.text() : "")).catch(() => data.explainText) : null;
    const [f, p, x] = await Promise.all([findings, prio, text]);
    setLive(state.hosts, state.runners);
    data.state = state;
    data.jobs = jobs || [];
    data.findings = f;
    if (prio) data.prio = p || (data.prioMissing ? null : data.prio);
    if (text) data.explainText = x || "";
    data.lastOK = Date.now();
    data.error = "";
    data.reads++;
  } catch (e) {
    // the controller is gone or restarting: the header says so, the page keeps the last read
    data.error = String(e);
  } finally {
    busy = false;
  }
}
let linesAt = 0;
export async function readLines(now = false) {
  if (!has("lines") || !want.lines || (!now && Date.now() - linesAt < 9000)) return;
  linesAt = Date.now();
  data.lines = await get<LinesView>("lines").catch(() => data.lines);
}
export async function readExplainText() {
  if (!has("explain")) { data.explainText = ""; return; }
  data.explainText = await fetch(API + "explain" + atParam("?")).then((r) => (r.ok ? r.text() : "")).catch(() => data.explainText);
}
async function readSlow() {
  data.series = await get<Series>("series").catch(() => data.series);
  await readCI();
}
let ciAt = 0;
/** readCI: the CI watch's trend and forecast, while it is on screen, at most once a minute (the trend moves by the day). */
export async function readCI() {
  if (!want.ci || !data.state || Date.now() - ciAt < 55000) return;
  ciAt = Date.now();
  const [trend, forecast] = await Promise.all([has("trend") ? get<any>("trend").catch(() => null) : null, has("forecast") ? get<any>("forecast").catch(() => null) : null]);
  if (trend) data.trend = trend;
  if (forecast) data.forecast = forecast;
}

/** start: read now, then the state every 3 s, the lines every 10 s while shown, the 24-hour series (and the CI watch while shown) every minute. */
export function start() {
  refresh().then(() => Promise.all([readLines(true), readSlow()]));
  setInterval(() => refresh().then(() => readLines()), 3000);
  setInterval(readSlow, 60000);
}

function multiply(s: State, n: number): State {
  const out = JSON.parse(JSON.stringify(s)) as any;
  for (let k = 1; k <= n; k++) {
    for (const r of s.runners) out.runners.push({ ...r, name: r.name + "-x" + k, ageSeconds: (r.ageSeconds || 0) - k });
    for (const j of (s.waitingJobs || []) as any[]) out.waitingJobs.push({ ...j, id: j.id ? j.id + "-x" + k : undefined, runId: (j.runId || 0) * 10 + k, githubJobId: j.githubJobId ? j.githubJobId * 10 + k : undefined });
  }
  for (const w of out.waiting || []) w.jobs = out.waitingJobs.filter((j: any) => j.class === w.class).length;
  return out;
}
