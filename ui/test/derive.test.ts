// What the views work out from the state (src/lib/derive.ts).
import { test } from "node:test";
import assert from "node:assert/strict";
import { jobKey, waitRows, whyText, waitCounts, resolve, jobRef, lineWhy, nearest, pressures, attentionCounts, untakenGroups, jobURL } from "../src/lib/derive.ts";
import { message } from "../src/lib/i18n.ts";
import type { State, WaitingJob } from "../src/lib/types.ts";

const wj = (id: string, cls: string, position: number, reason = "no host with 4cpu/20G free (a 2cpu/8G)"): WaitingJob => ({ id, class: cls, job: id, position, reason, runId: 7, waitedSeconds: 60 } as WaitingJob);
const state = (jobs: WaitingJob[], waiting: { class: string; jobs: number }[]): State => ({ hosts: [], runners: [], waitingJobs: jobs, waiting, incidents: [] } as unknown as State);

test("a class's open jobs beyond what placement defers are starting, first in line first", () => {
  const s = state([wj("b", "e2e", 2), wj("a", "e2e", 1), wj("c", "build", 3)], [{ class: "e2e", jobs: 1 }, { class: "build", jobs: 1 }]);
  const rows = waitRows(s);
  assert.deepEqual(rows.map((r) => [r.id, r._go]), [["a", true], ["b", false], ["c", false]]);
  assert.deepEqual(waitCounts(s), { waiting: 2, starting: 1 });
  assert.deepEqual(whyText(rows[0]), { go: true });
});

test("a job behind its class's next job, short of the same room, waits for that one", () => {
  const s = state([wj("a", "e2e", 1), wj("b", "e2e", 2)], [{ class: "e2e", jobs: 2 }]);
  const [a, b] = waitRows(s);
  assert.ok(whyText(a).text);
  assert.deepEqual(whyText(b), { behind: "a", cls: "e2e" });
  const rows = [{ name: "a", class: "e2e", waitingFor: a.reason }, { name: "b", class: "e2e", waitingFor: a.reason }];
  const w = lineWhy(rows);
  assert.deepEqual(w.get(rows[1]), { behind: "a", cls: "e2e" });
});

test("a link naming a job by GitHub's id, its run or its name finds it; pumasi's id is the key", () => {
  const j = { ...wj("p1", "e2e", 1), githubJobId: 991 } as WaitingJob;
  const s = state([j], []);
  for (const id of ["991", "p1", "7", "p1"]) assert.deepEqual(resolve({ kind: "job", id }, s, []), { kind: "job", id: "i:p1", expedite: undefined });
  assert.equal(jobKey({ githubJobId: 5 }), "g:5");
  assert.deepEqual(jobRef(j, s)!.body, { job: "p1" });
  const anon = { class: "e2e", job: "lint", runId: 3 } as WaitingJob;
  assert.equal(jobRef(anon, { ...s, url: "https://github.com/o/r" } as State)!.cli, "'https://github.com/o/r/actions/runs/3' --name 'lint'");
  assert.equal(jobRef(anon, s), null);
});

test("the pressure nearest its line is the one a cell shows", () => {
  const ps = pressures({ cpuPressure: 20, memPressure: 9, ioPressure: 21 }, { psiCpu: 40, psiMemory: 10, psiIo: 50 });
  assert.equal(nearest(ps), "mem 9% / 10%");
  assert.equal(nearest([]), "-");
});

test("the List's heading counts problems, classes waiting and notes apart, in both languages", () => {
  const c = attentionCounts([{ level: "problem" }, { level: "wait" }, { level: "wait" }, { level: "note" }, { level: "problem" }]);
  assert.deepEqual(c, { problems: 2, waiting: 2, notes: 1 });
  assert.equal(message("en", "att.problems", { n: 1 }), "1 problem");
  assert.equal(message("en", "att.waiting", { n: 2 }), "2 classes waiting");
  assert.equal(message("ko", "att.notes", { n: 3 }), "참고 3");
});

test("jobs waiting at GitHub group by the first class they may come to, the oldest group first; an older controller has none", () => {
  const u = (cls: string, w: number, classes?: string[]) => ({ class: cls, classes, job: "j" + w, repo: "o/r", runId: 5, githubJobId: w, waitedSeconds: w });
  const g = untakenGroups({ untaken: [u("light", 60, ["light", "light-mac"]), u("deploy", 9000), u("light", 600, ["light", "light-mac"])] });
  assert.deepEqual(g.map((x) => [x.cls, x.js.length, x.longest, x.classes]), [["deploy", 1, 9000, ["deploy"]], ["light", 2, 600, ["light", "light-mac"]]]);
  assert.deepEqual(untakenGroups({}), []);
  assert.deepEqual(untakenGroups({ untaken: [] }), []);
  assert.equal(jobURL({ repo: "o/r", runId: 5, githubJobId: 77 }), "https://github.com/o/r/actions/runs/5/job/77");
  assert.equal(jobURL({ repo: "o/r", runId: 5 }), "https://github.com/o/r/actions/runs/5");
  assert.equal(jobURL({ runId: 5 }), "");
});
