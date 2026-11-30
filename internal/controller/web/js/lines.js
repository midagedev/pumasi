// Lines: the last workflow runs pumasi saw, each drawn as a production line
// (GET api/lines). Stations are the run's jobs, left to right in the order
// their needs set; jobs waiting for a runner stand at the entrance; a job
// finished on a runner pumasi did not start is hatched. Nothing here touches
// the page until renderLines is called, so the layout is tested with node.
import { el, clock, dur } from "./util.js";

const NS = "http://www.w3.org/2000/svg";
const svg = (tag, attrs = {}, ...kids) => {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v);
  for (const k of kids.flat(Infinity)) if (k !== null && k !== undefined && k !== false) e.append(k);
  return e;
};

// Sizes of a station box, folded (one row per run) and open.
export const FOLDED = { w: 116, h: 18, gx: 22, gy: 4, entrance: 34 };
export const OPEN = { w: 164, h: 44, gx: 34, gy: 8, entrance: 70 };

// lineLayout places a line's stations: a column per depth, in the order the
// server gives (needs first, then as written), after the entrance when jobs
// wait. Edges run from the right of a need to the left of what needs it.
export function lineLayout(line, g) {
  const stations = line.stations || [];
  const depths = [...new Set(stations.map((s) => s.depth || 0))].sort((a, b) => a - b);
  const col = new Map(depths.map((d, i) => [d, i]));
  const x0 = line.waiting > 0 ? g.entrance + g.gx : 0;
  const rows = new Map();
  const boxes = new Map();
  for (const s of stations) {
    const c = col.get(s.depth || 0);
    const r = rows.get(c) || 0;
    rows.set(c, r + 1);
    boxes.set(s.id, { x: x0 + c * (g.w + g.gx), y: r * (g.h + g.gy), w: g.w, h: g.h, s });
  }
  const tall = Math.max(1, ...rows.values());
  const height = tall * (g.h + g.gy) - g.gy;
  const edges = [];
  for (const s of stations) {
    const to = boxes.get(s.id);
    for (const n of s.needs || []) {
      const from = boxes.get(n);
      if (!from || !to) continue;
      edges.push({ from: n, to: s.id, x1: from.x + from.w, y1: from.y + from.h / 2, x2: to.x, y2: to.y + to.h / 2 });
    }
  }
  const width = x0 + Math.max(1, depths.length) * (g.w + g.gx) - g.gx;
  return { boxes, edges, width, height, entrance: x0 > 0 ? { x: 0, y: 0, w: g.entrance, h: height } : null };
}

// offPumasi: every job of the station that had a runner had one pumasi did
// not start (a GitHub-hosted runner, another self-hosted one).
export function offPumasi(s) {
  const ran = (s.jobs || []).filter((j) => j.runner);
  return ran.length > 0 && ran.every((j) => !j.pumasi);
}

const DONE = new Set(["success", "failure", "cancelled", "skipped", "notrun"]);
const WORD = { pending: "not asked for yet", waiting: "waiting for a runner", running: "running", success: "succeeded", failure: "failed", cancelled: "cancelled", skipped: "skipped", notrun: "did not run" };

// lineCounts: "4 of 7 done · 1 running · 2 waiting".
export function lineCounts(line) {
  const ss = line.stations || [];
  const n = (f) => ss.filter(f).length;
  const done = n((s) => DONE.has(s.status)), running = n((s) => s.status === "running");
  return [`${done} of ${ss.length} done`, running ? `${running} running` : "", line.waiting ? `${line.waiting} waiting` : ""].filter(Boolean).join(" · ");
}

export const edgesWord = (e) => (e === "workflow" ? "needs from the workflow file" : e === "learned" ? "needs as pumasi learned them" : "needs not known");

const jobWord = (j) => (j.status === "completed" ? (j.conclusion === "success" ? "succeeded" : j.conclusion || "done") : j.status === "in_progress" ? "running" : "waiting");
const runnerWord = (j) => (!j.runner ? "-" : j.pumasi ? `${j.runner} (pumasi${j.host ? " on " + j.host : ""})` : `${j.runner} (not pumasi)`);
const secs = (a, b) => (new Date(b).getTime() - new Date(a).getTime()) / 1000;
function timesWord(j, now) {
  if (j.completed && j.started) return `waited ${dur(secs(j.queued, j.started))} · ran ${dur(secs(j.started, j.completed))}`;
  if (j.started) return `waited ${dur(secs(j.queued, j.started))} · running ${dur(secs(j.started, now))}`;
  return j.queued ? `waiting ${dur(secs(j.queued, now))}` : "";
}

function stationTitle(s, now) {
  const lines = [`${s.name}: ${WORD[s.status] || s.status}`];
  for (const j of s.jobs || []) lines.push(`${j.name} · ${jobWord(j)} · ${runnerWord(j)}${timesWord(j, now) ? " · " + timesWord(j, now) : ""}`);
  return lines.join("\n");
}

// drawLine: the line as SVG, folded or open.
function drawLine(line, open, now, uid) {
  const g = open ? OPEN : FOLDED;
  const L = lineLayout(line, g);
  const pad = 2;
  const hatch = `hatch-${uid}`;
  const root = svg("svg", { class: "line-svg" + (open ? " open" : ""), width: L.width + pad * 2, height: L.height + pad * 2, viewBox: `${-pad} ${-pad} ${L.width + pad * 2} ${L.height + pad * 2}`, role: "img",
    "aria-label": `${line.workflow || "run"}: ${lineCounts(line)}` },
  svg("defs", {}, svg("pattern", { id: hatch, width: 6, height: 6, patternUnits: "userSpaceOnUse", patternTransform: "rotate(45)" }, svg("rect", { width: 6, height: 6, class: "hatch-bg" }), svg("line", { x1: 0, y1: 0, x2: 0, y2: 6, class: "hatch-line" }))));
  for (const e of L.edges) {
    const mx = (e.x1 + e.x2) / 2;
    root.append(svg("path", { class: "edge", d: `M${e.x1},${e.y1} C${mx},${e.y1} ${mx},${e.y2} ${e.x2},${e.y2}` }));
  }
  if (L.entrance) {
    const E = L.entrance;
    root.append(svg("g", { class: "entrance" }, svg("title", {}, `${line.waiting} ${line.waiting === 1 ? "job waits" : "jobs wait"} for a runner`),
      svg("rect", { x: E.x, y: E.y, width: E.w, height: g.h, rx: 4 }),
      svg("text", { x: E.x + E.w / 2, y: g.h / 2 + 4, "text-anchor": "middle" }, open ? `${line.waiting} waiting` : String(line.waiting))));
  }
  for (const b of L.boxes.values()) {
    const s = b.s;
    const off = DONE.has(s.status) && offPumasi(s);
    const one = (s.jobs || []).length === 1 && s.jobs[0].url ? s.jobs[0].url : null;
    const kids = [svg("title", {}, stationTitle(s, now)),
      svg("rect", { x: b.x, y: b.y, width: b.w, height: b.h, rx: 4, class: "box" }),
      off ? svg("rect", { x: b.x, y: b.y, width: b.w, height: b.h, rx: 4, class: "hatch", fill: `url(#${hatch})` }) : null,
      svg("rect", { x: b.x, y: b.y, width: 4, height: b.h, class: "lamp" })];
    const name = s.name + ((s.jobs || []).length > 1 ? ` ×${s.jobs.length}` : "");
    if (open) {
      const j0 = (s.jobs || []).find((j) => j.status === "in_progress") || (s.jobs || [])[0];
      const sub = (s.jobs || []).length > 1 ? `${s.jobs.filter((j) => j.status === "completed").length}/${s.jobs.length} done` : WORD[s.status];
      kids.push(svg("text", { x: b.x + 10, y: b.y + 17, class: "name" }, clip(name, 22)),
        svg("text", { x: b.x + 10, y: b.y + 33, class: "sub" }, clip(sub + (j0 && j0.runner ? " · " + (j0.pumasi ? j0.host || "pumasi" : "not pumasi") : ""), 26)));
    } else kids.push(svg("text", { x: b.x + 8, y: b.y + 13, class: "name" }, clip(name, 18)));
    const grp = svg("g", { class: `st st-${s.status}${off ? " off" : ""}`, "data-station": s.id }, kids);
    root.append(open && one ? svg("a", { href: one, target: "_blank", rel: "noopener" }, grp) : grp);
  }
  return root;
}

const clip = (t, n) => (t.length > n ? t.slice(0, n - 1) + "…" : t);

// ---------------------------------------------------------------- the section
const opened = new Set(); // runs opened, by repo#id: kept across polls
let drawn = "";

// renderLines fills the Lines section from api/lines; it draws again only
// when the answer or what is open changed, so a running station's pulse is
// not restarted at every poll.
function renderLines(view, box, now = Date.now(), force = false) {
  if (!box) return;
  // the moment of the answer and of GitHub's are left out, and times to the second
  const key = JSON.stringify(view, (k, v) => (k === "at" || k === "fetched" ? undefined : v)).replace(/\.\d+Z/g, "Z") + [...opened].join(",");
  if (!force && key === drawn) return;
  drawn = key;
  if (!view) { box.replaceChildren(el("p", { class: "empty", text: "loading…" })); return; }
  const lines = view.lines || [];
  if (!lines.length) { box.replaceChildren(el("p", { class: "empty", text: view.note || "no workflow runs yet" })); return; }
  box.replaceChildren(...lines.map((l, i) => runEl(l, i, now, box)));
}

function runEl(l, i, now, box) {
  const id = `${l.repo}#${l.runId}`;
  const open = opened.has(id);
  const tone = l.status === "completed" ? (l.conclusion === "success" ? "ok" : l.conclusion === "cancelled" ? "off" : "bad") : l.status === "in_progress" ? "run" : "warn";
  const head = el("button", { type: "button", class: "run-head", "aria-expanded": String(open), onclick: () => flip(id, box) },
    el("span", { class: `dot ${tone === "run" ? "ready" : tone}` }),
    el("b", { text: l.workflow || "workflow" }),
    l.branch ? el("span", { class: "muted", text: l.branch }) : null,
    el("span", { class: "muted", text: lineCounts(l) }),
    el("span", { class: "edges " + (l.edges || "none"), text: edgesWord(l.edges) }),
    l.error ? el("span", { class: "problem", text: "GitHub did not answer" }) : null);
  const link = l.url ? el("a", { class: "run-link", href: l.url, target: "_blank", rel: "noopener", text: `run ${l.runId}` + (l.attempt > 1 ? ` (attempt ${l.attempt})` : "") }) : el("span", { class: "run-link muted", text: `run ${l.runId}` });
  const kids = [el("div", { class: "run-top" }, head, link), el("div", { class: "line-wrap", onclick: () => flip(id, box) }, drawLine(l, open, now, i))];
  if (open) {
    const notes = [l.edgesNote ? "Needs: " + l.edgesNote + "." : "", l.error || ""].filter(Boolean);
    if (notes.length) kids.push(el("p", { class: "note", text: notes.join(" ") }));
    kids.push(el("div", { class: "scroll" }, el("table", { class: "run-jobs" },
      el("thead", {}, el("tr", {}, ["Station", "Job", "Status", "Runner", "Queued", "Started", "Finished", ""].map((t) => el("th", { text: t })))),
      el("tbody", {}, (l.stations || []).flatMap((s) => (s.jobs.length ? s.jobs : [null]).map((j) => el("tr", { class: j && !j.pumasi && j.runner ? "off" : "" },
        el("td", { text: s.name }),
        el("td", { text: j ? j.name : "-" }),
        el("td", { class: j ? (j.conclusion === "failure" ? "problem" : j.status !== "completed" ? "waiting" : "muted") : "muted", text: j ? jobWord(j) : WORD[s.status] }),
        el("td", { text: j ? runnerWord(j) : "-" }),
        el("td", { class: "muted", text: j && j.queued ? clock(j.queued) : "-" }),
        el("td", { class: "muted", text: j && j.started ? clock(j.started) : "-" }),
        el("td", { class: "muted", text: j && j.completed ? clock(j.completed) : "-" }),
        el("td", {}, j && j.url ? el("a", { href: j.url, target: "_blank", rel: "noopener", text: "job" }) : null))))))));
  }
  return el("article", { class: "run" + (open ? " open" : ""), "data-run-id": l.runId }, kids);
}

let lastView = null;
// flip opens or folds a run, between polls too
function flip(id, box) {
  if (opened.has(id)) opened.delete(id); else opened.add(id);
  renderLines(lastView, box, Date.now(), true);
}
// setLines draws an answer of api/lines into box (the section's body).
export function setLines(view, box, now) {
  lastView = view;
  renderLines(view, box, now);
}
