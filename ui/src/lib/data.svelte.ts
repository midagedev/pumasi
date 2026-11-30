// The controller's JSON, read on a timer and kept here for every section.
// Only the APIs the controller lists in /api/state's "api" are asked for.
import type { State, FinishedJob, Series, LinesView, Finding } from "./types.ts";

// where the API is: index.html says, relative to this page (../api/ at /next/)
const meta = document.querySelector('meta[name="pumasi-api"]')?.getAttribute("content") || "api/";
const API = new URL(meta, location.href).pathname;

// a demo pinned with ?at= is asked about that moment (and runs on from it)
const params = new URLSearchParams(location.search);
const at0 = params.get("at") !== null ? Number(params.get("at")) : null;
const t0 = performance.now();
const atParam = () => (at0 === null ? "" : "at=" + Math.round(at0 + (performance.now() - t0) / 1000));

export const data = $state({
  state: null as State | null,
  jobs: [] as FinishedJob[],
  series: null as Series | null,
  lines: null as LinesView | null,
  findings: [] as Finding[],
  lastOK: 0,
  error: "",
});

async function get<T>(path: string): Promise<T> {
  const sep = path.includes("?") ? "&" : "?";
  const a = atParam();
  const r = await fetch(API + path + (a ? sep + a : ""), { cache: "no-store" });
  if (!r.ok) throw new Error(path + " " + r.status);
  return r.json() as Promise<T>;
}

const has = (name: string) => (data.state?.api || []).includes(name);

async function readState() {
  try {
    const [state, jobs] = await Promise.all([get<State>("state"), get<FinishedJob[]>("jobs")]);
    data.state = state;
    data.jobs = jobs || [];
    if (has("explain")) data.findings = (await get<{ findings: Finding[] }>("explain?format=json").catch(() => ({ findings: data.findings }))).findings || [];
    data.lastOK = Date.now();
    data.error = "";
  } catch (e) {
    data.error = String(e);
  }
}
async function readLines() {
  if (has("lines")) data.lines = await get<LinesView>("lines").catch(() => data.lines);
}
async function readSeries() {
  data.series = await get<Series>("series").catch(() => data.series);
}

/** start: read now, then state every 3 s, lines every 10 s, the 24-hour series every minute. */
export function start() {
  readState().then(() => Promise.all([readLines(), readSeries()]));
  setInterval(readState, 3000);
  setInterval(readLines, 10000);
  setInterval(readSeries, 60000);
}
