import { test } from "node:test";
import assert from "node:assert/strict";
import { lanes, problemRows } from "../src/lib/timeline.ts";
import { memParts, cpuParts, hostState } from "../src/lib/hosts.ts";
import { lineLayout, offPumasi, FOLDED } from "../src/lib/lineLayout.ts";
import type { FinishedJob, Host, Incident, Runner, Station } from "../src/lib/types.ts";

const T = Date.parse("2026-01-01T12:00:00Z");
const iso = (min: number) => new Date(T + min * 60000).toISOString();
const job = (host: string, from: number, to: number): FinishedJob => ({ runner: "r", class: "c", host, job: "j", state: "done", result: "succeeded", createdAt: iso(from), startedAt: iso(from), finishedAt: iso(to), waitSec: 0, runSec: (to - from) * 60 });

test("jobs that overlap on a host take separate lanes; one that starts after another ends reuses its lane", () => {
  const hs = lanes([job("a", 0, 10), job("a", 5, 15), job("a", 12, 20), job("b", 0, 5), job("a", -200, -150)], T - 60 * 60000, T + 60 * 60000);
  assert.deepEqual(hs.map((h) => [h.host, h.lanes, h.bars.length]), [["a", 2, 3], ["b", 1, 1]]);
  assert.deepEqual(hs[0].bars.map((b) => b.lane), [0, 1, 0]);
});

test("problems of the last day, one row per kind, open ones first and running to now", () => {
  const inc = (kind: string, from: number, to?: number): Incident => ({ key: kind + from, kind, openedAt: iso(from), resolvedAt: to === undefined ? undefined : iso(to), detail: "" });
  const open = [inc("disk-low", -30)];
  const recent = [inc("rerun", -120, -100), inc("rerun", -60, -50), open[0], inc("rerun", -3000, -2000)];
  const rows = problemRows(open, recent, T);
  assert.deepEqual(rows.map((r) => [r.kind, r.open, r.count]), [["disk-low", true, 1], ["rerun", false, 2]]);
  assert.equal(rows[0].spans[0].to, T);
});

test("a host's memory splits into its classes, other use, reserve and free, summing to the total", () => {
  const G = 2 ** 30;
  const h: Host = { name: "h", kind: "linux", os: "linux", cpus: 16, memBytes: 64 * G, otherMem: 8 * G, keepMem: 4 * G, otherCpus: 2, runners: 2, reachable: true, cpuShare: 1.5 };
  const rs: Runner[] = [{ name: "a", class: "x", host: "h", state: "busy", heldMem: 10 * G, heldCpus: 4 }, { name: "b", class: "y", host: "h", state: "idle", estMem: 6 * G, estCpus: 2 }, { name: "c", class: "x", host: "other", state: "busy", heldMem: 99 * G }];
  const m = memParts(h, rs);
  assert.equal(m.total, 64 * G);
  assert.equal(m.parts.reduce((a, p) => a + p.v, 0), 64 * G);
  assert.deepEqual(m.parts.map((p) => [p.cls || p.key, p.v / G]), [["x", 10], ["y", 6], ["other", 8], ["reserve", 4], ["free", 36]]);
  const c = cpuParts(h, rs);
  assert.equal(c.total, 24);
  assert.equal(c.parts.find((p) => p.key === "free")!.v, 16);
  assert.equal(hostState(h), "ok");
  assert.equal(hostState({ ...h, reachable: false }), "unreachable");
  assert.equal(hostState({ ...h, closed: "disk" }), "closed");
});

test("a line: stations in columns by depth, behind an entrance when jobs wait", () => {
  const st = (id: string, depth: number, needs: string[] = []): Station => ({ id, name: id, depth, needs, status: "success", jobs: [] });
  const L = lineLayout({ stations: [st("a", 0), st("b", 1, ["a"]), st("c", 1, ["a"])], waiting: 2 }, FOLDED);
  const x0 = FOLDED.entrance + FOLDED.gx;
  assert.equal(L.boxes.get("a")!.x, x0);
  assert.equal(L.boxes.get("c")!.y, FOLDED.h + FOLDED.gy);
  assert.equal(L.edges.length, 2);
  assert.ok(L.entrance);
  assert.equal(L.width, x0 + 2 * (FOLDED.w + FOLDED.gx) - FOLDED.gx);
  assert.equal(lineLayout({ stations: [st("a", 0)], waiting: 0 }, FOLDED).entrance, null);
  assert.equal(offPumasi({ ...st("x", 0), jobs: [{ name: "j", status: "completed", runner: "gh", pumasi: false }, { name: "k", status: "completed", pumasi: false }] }), true);
  assert.equal(offPumasi({ ...st("x", 0), jobs: [{ name: "j", status: "completed", runner: "p", pumasi: true }] }), false);
});
