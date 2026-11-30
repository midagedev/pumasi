// What the page shows: the view, the selection whose details are open, motion.
// The address keeps them, so a link opens the same thing (?view=, ?host=, …).
import { data, readCI, readExplainText, refresh, want } from "./data.svelte.ts";
import { jobKey, resolve, type Sel } from "./derive.ts";

export type View = "overview" | "map" | "list";
const params = new URLSearchParams(location.search);
const reduce = matchMedia("(prefers-reduced-motion: reduce)");
const v0 = params.get("view");

export const ui = $state({
  view: (v0 === "map" || v0 === "list" ? v0 : "overview") as View,
  sel: null as Sel | null,
  motion: params.get("motion") ? params.get("motion") !== "off" : !reduce.matches,
  prioView: v0 === "priority",
});
reduce.addEventListener("change", () => { if (!params.get("motion")) ui.motion = !reduce.matches; });

/** hooks the map sets: move the camera to a selection. */
export const mapHooks: { focus: ((sel: Sel, instant?: boolean) => void) | null } = { focus: null };

// a deep link names what to open once the state is read
let deep: Sel | null = null;
for (const k of ["host", "class", "runner", "job"] as const) if (params.get(k)) deep = { kind: k, id: params.get(k)! };
if (params.get("panel") === "explain") deep = { kind: "explain" };
if (ui.prioView) deep = deep || { kind: "priority" };
/** openDeep: the selection a link asked for, once there is a state to find it in. */
export function openDeep() {
  if (!deep || !data.state) return;
  const d = deep;
  deep = null;
  select(d, true);
}

function writeQuery(mut: (q: URLSearchParams) => void) {
  const q = new URLSearchParams(location.search);
  mut(q);
  const s = q.toString().replace(/%2C/g, ",");
  history.replaceState(null, "", s ? "?" + s : location.pathname);
}

/** select: open the details of something (or close them, null). */
export function select(sel: Sel | null, fromLink = false) {
  if (sel && data.state) sel = resolve(sel, data.state, data.jobs);
  if (sel && (sel.kind === "priority" || sel.kind === "mode") && !data.prio && !data.prioMissing) setTimeout(refresh, 0);
  if (sel && sel.kind === "explain") { want.explainText = true; readExplainText(); }
  else want.explainText = ui.view === "list";
  if (!sel || sel.kind !== "priority") ui.prioView = false;
  if (sel && sel.kind === "priority") ui.prioView = true;
  ui.sel = sel;
  writeQuery((q) => {
    for (const k of ["host", "class", "runner", "job", "panel"]) q.delete(k);
    if (sel && (sel.kind === "host" || sel.kind === "class" || sel.kind === "runner") && sel.id) q.set(sel.kind, sel.id);
    // a job by the id a link takes: pumasi's, else GitHub's, else its run's
    if (sel && sel.kind === "job" && sel.id) q.set("job", linkId(sel.id));
    if (sel && sel.kind === "explain") q.set("panel", "explain");
    if (q.get("view") === "priority" && !(sel && sel.kind === "priority")) q.delete("view");
  });
  if (sel && ui.view === "map" && mapHooks.focus) mapHooks.focus(sel, fromLink);
}

function linkId(key: string): string {
  const j = (data.state?.waitingJobs || []).find((x) => jobKey(x) === key);
  return j ? String(j.id || j.githubJobId || j.runId) : key.replace(/^[ig]:/, "");
}

export function togglePrio() {
  if (ui.sel && ui.sel.kind === "priority") select(null);
  else select({ kind: "priority" });
}

export function setView(v: View) {
  ui.view = v;
  want.lines = v !== "map";
  want.ci = v !== "overview";
  want.explainText = v === "list" || (!!ui.sel && ui.sel.kind === "explain");
  if (want.explainText) readExplainText();
  readCI();
  writeQuery((q) => { if (v === "overview") q.delete("view"); else q.set("view", v); });
}
want.lines = ui.view !== "map";
want.ci = ui.view !== "overview";
want.explainText = ui.view === "list";

/** theme: dark or light, set before the first paint (index.html); the toggle keeps the choice. */
export const look = $state({ theme: (document.documentElement.dataset.theme === "dark" ? "dark" : "light") as "dark" | "light" });
export function toggleTheme() {
  const v = look.theme === "dark" ? "light" : "dark";
  look.theme = v;
  document.documentElement.dataset.theme = v;
  try { localStorage.setItem("pumasi.theme", v); } catch { /* this page only */ }
  // a page opened with ?theme= keeps the choice made since in its address
  const q = new URLSearchParams(location.search);
  if (q.has("theme")) { q.set("theme", v); history.replaceState(null, "", "?" + q.toString().replace(/%2C/g, ",")); }
}

/** toggleMotion: the page's own motion switch (or ?motion=off) stops the map and the lines' pulse. */
export function toggleMotion() {
  ui.motion = !ui.motion;
  // a page opened with ?motion= keeps the choice made since in its address
  if (params.has("motion")) writeQuery((q) => q.set("motion", ui.motion ? "on" : "off"));
}
