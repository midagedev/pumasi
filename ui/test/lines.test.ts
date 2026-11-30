// @ts-nocheck: the classic dashboard's tests of the lines, of lineLayout.ts
// (ported from lines.js) and the words of the line in en.ts.
import test from "node:test";
import assert from "node:assert/strict";
import { lineLayout, offPumasi, DONE, FOLDED, OPEN } from "../src/lib/lineLayout.ts";
import { message } from "../src/lib/i18n.ts";

// as the Lines section writes them
const lineCounts = (l) => {
  const d = l.stations.filter((s) => DONE.has(s.status)).length, r = l.stations.filter((s) => s.status === "running").length;
  return [message("en", "line.done", { d, n: l.stations.length }), r ? message("en", "line.running", { n: r }) : "", l.waiting ? message("en", "line.waiting", { n: l.waiting }) : ""].filter(Boolean).join(" · ");
};
const edgesWord = (e) => message("en", "line.edges." + e);

const st = (id, depth, status, needs = [], jobs = []) => ({ id, name: id, depth, status, needs, jobs });
const line = {
  waiting: 1,
  edges: "workflow",
  stations: [
    st("changes", 0, "success", [], [{ runner: "GitHub Actions 3", pumasi: false }]),
    st("lint", 1, "running", ["changes"], [{ runner: "p-1", pumasi: true }]),
    st("test", 1, "waiting", ["changes"], [{ runner: "" }]),
    st("all-green", 2, "pending", ["lint", "test", "gone"]),
  ],
};

test("stations stand a column per depth, after the entrance when jobs wait", () => {
  const L = lineLayout(line, OPEN);
  const x = (id) => L.boxes.get(id).x, y = (id) => L.boxes.get(id).y;
  assert.ok(L.entrance && L.entrance.x === 0);
  assert.equal(x("changes"), OPEN.entrance + OPEN.gx);
  assert.ok(x("changes") < x("lint") && x("lint") === x("test") && x("test") < x("all-green"));
  assert.ok(y("lint") < y("test"), "a column keeps the server's order");
  assert.equal(L.height, 2 * OPEN.h + OPEN.gy);
  assert.equal(L.width, x("all-green") + OPEN.w);
});

test("edges run from a need's right to the left of what needs it; one naming no station is left out", () => {
  const L = lineLayout(line, FOLDED);
  assert.equal(L.edges.length, 4);
  for (const e of L.edges) assert.ok(e.x1 < e.x2, `${e.from} -> ${e.to} runs right`);
  assert.ok(!L.edges.some((e) => e.from === "gone"));
});

test("no entrance when nothing waits", () => {
  const L = lineLayout({ ...line, waiting: 0 }, FOLDED);
  assert.equal(L.entrance, null);
  assert.equal(L.boxes.get("changes").x, 0);
});

test("a station is off pumasi when every job that had a runner had another's", () => {
  assert.equal(offPumasi(line.stations[0]), true);
  assert.equal(offPumasi(line.stations[1]), false);
  assert.equal(offPumasi(line.stations[2]), false, "no runner yet is not off pumasi");
  assert.equal(offPumasi({ jobs: [{ runner: "a", pumasi: true }, { runner: "b", pumasi: false }] }), false);
});

test("the line's words", () => {
  assert.equal(lineCounts(line), "1 of 4 done · 1 running · 1 waiting");
  assert.equal(edgesWord("learned"), "needs as pumasi learned them");
  assert.equal(edgesWord("none"), "needs not known");
});
