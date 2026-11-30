// @ts-nocheck: the classic dashboard's tests, as they are, of the copy of its
// helpers in src/legacy (the map and the panels use them). The classic copy
// keeps its own (internal/controller/webtest).
import test from "node:test";
import assert from "node:assert/strict";
import { expectText, expressRow, hostLoad, readyLine, shownRatio, stepOf, machineShare, cardGB, moreProblems, attentionWords, aheadOf, aheadMay, aheadJobs, aheadWarm, startedFor, gaveOther, cardHead, restOf } from "../src/legacy/util.js";
import { markField, keepFields, putFields, clearFields } from "../src/legacy/util.js";

const GiB = 1024 ** 3;

// The same cases as TestExpectText (demo_test.go): the controller and the
// dashboard say a forecast in the same words.
test("expectText says which job a wait is for, as the controller does", () => {
  const R = [{ name: "r1", host: "h1", job: "e2e", ageSeconds: 200 }, { name: "r2", host: "h1", job: "e2e", ageSeconds: 70 }, { name: "r3", host: "h1", job: "build" }, { name: "r4", host: "h1", job: "pack" }];
  for (const [e, self, want, wait, rs] of [
    [{ inSeconds: 40, host: "h1" }, "lint", "starts in under a minute on h1", "", R],
    [{ inSeconds: 150, host: "h1", after: "e2e", afterRunner: "r1" }, "lint", "starts in ~3m on h1, when e2e ends", "", R.slice(0, 1)],
    [{ inSeconds: 6000, host: "h2", after: "build", afterRunner: "r3" }, "lint", "starts in ~1h40m on h2, when build on h1 ends", "", R],
    [{ inSeconds: 30, host: "h1", after: "pack", afterRunner: "r4" }, "pack", "starts in under a minute on h1, when another pack ends", "", R],
    [{ inSeconds: 150, host: "h1", after: "lint" }, "test", "starts in ~3m on h1, after the lint waiting ahead of it", "", R],
    [{ inSeconds: 30, host: "h1", after: "e2e", afterRunner: "r1" }, "lint", "starts in under a minute on h1, when the e2e running there for 3m ends", "e2e", R],
    [{ inSeconds: 30, host: "h1", after: "e2e", afterRunner: "r2" }, "lint", "starts in under a minute on h1, when the e2e running there for 1m ends", "e2e", R],
    [{ inSeconds: 30, host: "h2", after: "build", afterRunner: "r3" }, "lint", "starts in under a minute on h2, when the build running on h1 ends", "build", R],
    [{ inSeconds: 150, host: "h1", after: "pack", afterRunner: "r4", afterWith: 2 }, "lint", "starts in ~3m on h1, when pack ends, once 2 others there have ended too", "", R],
    [{ inSeconds: 150, host: "h1", after: "e2e", afterRunner: "r2", afterWith: 1 }, "lint", "starts in ~3m on h1, when the e2e running there for 1m ends, once 1 other there has ended too", "", R],
  ]) assert.equal(expectText(e, rs, self, wait ? [{ job: wait }] : []), want);
});

// A host's ready runners are counted the same in its word, its line in the
// hosts list and the header (every runner up with no job), whether or not
// each gives way.
test("a host's ready runners are all counted, those that give way among them", () => {
  const h = { name: "h1", reachable: true, memBytes: 64 * GiB, cpus: 16, freeMem: 2 * GiB, freeCpus: 1, runners: 4 };
  const run = (o) => ({ host: "h1", state: "idle", estMem: 8 * GiB, estCpus: 2, ...o });
  const rs = [run({ job: "e2e", state: "busy", estMem: 40 * GiB, estCpus: 10 }), run({ givesWay: true }), run({ givesWay: true }), run({})];
  const L = hostLoad(h, rs);
  assert.equal(L.word, "3 ready");
  assert.equal(L.ready, 3);
  assert.equal(L.giving, 2);
  assert.match(readyLine(L), /^3 ready; 2 give way: /);
  assert.match(readyLine(hostLoad(h, rs.slice(0, 3))), /^2 ready runners give way: /);
  assert.equal(readyLine(hostLoad(h, [rs[0], rs[3]])), "1 ready runner keeps its room");
});

// The room kept on the map is the expedited job's, not that of a job ahead of
// it in its class that it pulls along (also "expedite" in the line).
test("expressRow picks the job expedited by hand", () => {
  const p = {
    expedited: [{ job: "j9", githubJobId: 9, position: 3 }],
    line: [
      { job: "j1", level: "normal", position: 1 },
      { job: "j7", level: "expedite", position: 2, why: "ahead of j9 in its class" },
      { job: "j9", githubJobId: 9, level: "expedite", position: 3, waitingFor: "h1" },
    ],
  };
  assert.equal(expressRow(p).job, "j9");
  assert.equal(expressRow({ ...p, expedited: [{ job: "j9", position: 0 }] }), null);
});

// A host as full as that only by runners with no job (ready ones keeping
// their room, starting ones) runs nothing: it is HELD, not BUSY or FULL.
test("a host whose room is held by runners with no job is held, not busy", () => {
  const h = { name: "h1", reachable: true, memBytes: 32 * GiB, cpus: 16, freeMem: 6 * GiB, freeCpus: 10, runners: 2 };
  const idle = { host: "h1", state: "idle", estMem: 12 * GiB, estCpus: 2 };
  const starting = { host: "h1", state: "starting", estMem: 12 * GiB, estCpus: 2 };
  assert.equal(hostLoad(h, [idle, starting]).word, "held");
  // with a job running, the same room is busy
  assert.equal(hostLoad(h, [{ ...idle, job: "e2e", state: "busy" }, starting]).word, "busy");
});

// The CI panel's percent is what the two values beside it make as written.
test("shownRatio uses the values as the panel writes them", () => {
  assert.equal(Math.round(shownRatio("time", 86.4, 121.6) * 100), 42);
  assert.equal(Math.round(shownRatio("memory", 8.48 * GiB, 11.53 * GiB) * 100), 35);
  assert.ok(isNaN(shownRatio("time", 0, 10)));
});

// A job that got faster names the step that shrank most, not the first one.
test("stepOf names the step that moved most the way the job did", () => {
  const steps = [{ name: "Set up job", before: 3, after: 2 }, { name: "Install", before: 25, after: 20 }, { name: "Typecheck", before: 47.5, after: 37 }, { name: "Lint", before: 5, after: 6 }];
  assert.equal(stepOf({ ratio: -0.22, steps }).name, "Typecheck");
  assert.equal(stepOf({ ratio: 0.1, steps }).name, "Lint");
  assert.equal(stepOf({ ratio: 0.1, steps: [] }), null);
});

// held + machine + free on a host's card add up to its memory as written:
// 128 GB, held 105.7 (reads 106), free 3.62 (reads 3.6): machine 18.4; and
// 32 GB, held 25.7, free 6.3: no machine share, and the two read 25.7 + 6.3.
test("a host card's machine share makes held + machine + free its memory", () => {
  const M = { lend: 128 * GiB, held: 80 * GiB, kept: 12.7 * GiB, give: 13 * GiB, free: 3.62 * GiB };
  assert.equal(machineShare(M), 18.4);
  assert.equal(machineShare({ lend: 24 * GiB, held: 16 * GiB, kept: 0, give: 0, free: 8 * GiB }), 0);
  assert.equal(machineShare({ lend: 32 * GiB, held: 25.7 * GiB, kept: 0, give: 0, free: 6.3 * GiB }), 0);
  assert.deepEqual([cardGB(25.7), cardGB(26), cardGB(0.66), cardGB(105.7), cardGB(99.96)], ["25.7", "26", "0.7", "106", "100"]);
});

// One meaning for "problem": the header's count, the alarm board and the List's
// problem cards are the same findings; the List's other cards are classes
// waiting and notes, as /api/explain's levels.
test("a problem is a problem finding, and the List counts waits and notes apart", () => {
  const incidents = [{ kind: "ci-too-slow", subject: "unit-tests" }];
  const fs = [{ level: "problem", kind: "ci-too-slow", subject: "unit-tests" }, { level: "problem", kind: "host", subject: "linux-spare" },
    { level: "problem", kind: "warning", subject: "credentials" }, { level: "wait", kind: "waiting", subject: "e2e" }, { level: "note", kind: "overflow", subject: "light" }];
  assert.deepEqual(moreProblems(incidents, fs).map((f) => f.subject), ["linux-spare"]);
  assert.equal(attentionWords(fs), "3 problems · 1 class waiting · 1 note");
  assert.equal(attentionWords(fs.slice(0, 1)), "1 problem");
  assert.equal(attentionWords([]), "");
});

// Two release runners started ahead and a pr-checks one kept warm make the
// host's 3 READY: the ahead tag says all three.
test("an ahead tag counts the host's runners kept warm", () => {
  const ah = (name) => ({ name, host: "a", class: "release", state: "idle", ahead: "package expected in ~5s, when release-check ends" });
  const rs = [ah("r1"), ah("r2"), { name: "w", host: "a", class: "pr-checks", state: "idle" }, { name: "x", host: "b", class: "pr-checks", state: "idle" }];
  assert.equal(aheadJobs(rs, rs[0]), "package");
  assert.equal(aheadWarm(rs, rs[0]), "plus 1 kept warm");
  assert.equal(aheadWarm(rs.slice(0, 2), rs[0]), "");
  const st = [{ ...ah("r1"), state: "starting" }, ah("r2"), ...["p", "d1", "d2"].map((name) => ({ name, host: "a", class: "deploy", state: "idle" }))];
  assert.equal(aheadWarm(st, st[1]), "plus 3 kept warm");
});

// The demo's release (seed 1, 4142s): the runner started for package (arm64)
// listens while the one for package (amd64) still starts, and GitHub hands
// it package (amd64). Neither tag may name one job: each may get either.
test("a runner started ahead names every job it may get, not the one its start counted", () => {
  const ah = (name, job, state = "idle") => ({ name, host: "a", class: "release", state, ahead: `${job} expected in ~5s, when release-check ends` });
  const rs = [ah("arm", "package (arm64)"), ah("amd", "package (amd64)", "starting"), { name: "w", host: "a", class: "pr-checks", state: "idle", ahead: "lint expected in ~3s, when build ends" }];
  assert.equal(aheadJobs(rs, rs[0]), "package (amd64) or package (arm64)");
  assert.equal(aheadJobs(rs, rs[1]), "package (amd64) or package (arm64)");
  // alone, it names its one job; a job of its class already waiting goes first
  assert.equal(aheadJobs(rs.slice(0, 1), rs[0]), "package (arm64)");
  assert.equal(aheadJobs(rs, rs[0], [{ class: "release", job: "sign" }, { class: "e2e", job: "x" }]), "sign, package (amd64) or 1 more");
  // what needs release-check is the expected jobs alone, not the one waiting
  const M = aheadMay(rs, rs[0], [{ class: "release", job: "sign" }]);
  assert.deepEqual([M.expected, M.waiting, M.after], [["package (amd64)", "package (arm64)"], ["sign"], ["release-check"]]);
  // once it runs a job it is not ahead, even before GitHub names the job
  assert.equal(aheadOf({ ...rs[0], job: "package (amd64)" }), null);
  assert.equal(aheadOf({ ...rs[0], state: "busy" }), null);
  assert.equal(aheadJobs(rs, { ...rs[0], state: "busy" }), "");
});

// A start decision names a job; GitHub may hand the runner another. The
// runner's panel says so rather than leave the decision to read as its job.
test("a runner given another job than its start named says so", () => {
  const ahead = "ahead: package (arm64) expected in ~5s, when release-check ends (1 of 1 expected), holds 1.8cpu/3.9G of the free 19.5cpu/12.1G";
  const regular = "takes 1.9cpu/3.8G of the free 24.4cpu/12.8G for package (arm64) (learned from 10 runs, the largest 1.5cpu/3.1G); ahead of x in its class";
  assert.equal(startedFor(ahead), "package (arm64)");
  assert.equal(startedFor(regular), "package (arm64)");
  assert.equal(startedFor("takes 1.9cpu/3.8G of the free 24.4cpu/12.8G (learned from 10 runs, the largest 1.5cpu/3.1G)"), "");
  assert.equal(startedFor("warm: kept up for the class's next job (1 of 1), holds 1.0cpu/2.0G"), "");
  for (const reason of [ahead, regular]) {
    const ds = [{ action: "start", reason }];
    assert.equal(gaveOther(ds, "package (amd64)"), "Started for package (arm64); GitHub gave it package (amd64) instead: it hands a class's next job to whichever of its runners listens first.");
    assert.equal(gaveOther(ds, "package (arm64)"), "");
    assert.equal(gaveOther(ds, ""), "");
  }
});

// A host card's name stays whole: on a phone's narrow card a long state word
// goes on a line of its own; on a wide card both share the first line.
test("a host card gives a long state word its own line rather than cut the name", () => {
  const measure = (s, px) => s.length * px * 0.62; // a stand-in for the canvas's widths
  const phone = cardHead(measure, "linux-server", "5 READY", 150);
  assert.equal(phone.stacked, true);
  assert.ok(measure("linux-server", phone.fs) <= 150 - 20, "the whole name fits the line");
  assert.equal(cardHead(measure, "wsl-desktop", "CLOSED", 150).stacked, true);
  const wide = cardHead(measure, "linux-server", "5 READY", 250);
  assert.deepEqual([wide.stacked, wide.fs >= 12], [false, true]);
  assert.equal(cardHead(measure, "mac", "OK", 150).stacked, false);
});

// The CPU line on the List and the wall: held + other use + free make the whole
// as written (48 - 27 - 20 = 1).
test("restOf is the whole less its parts as written", () => {
  assert.equal(restOf("48", "27", "0", "20"), 1);
  assert.equal(restOf(32, 25.7, 6.3), 0);
  assert.equal(restOf("24", "18.6", "4.4"), 1);
});

test("a write refused on this same machine says the token is asked of loopback too", async () => {
  const { tokenText } = await import("../src/legacy/util.js");
  assert.match(tokenText(true, true, false), /from this machine too/);
  assert.match(tokenText(true, true, true), /refused this token/);
  assert.doesNotMatch(tokenText(false, true, false), /this machine too/);
  assert.match(tokenText(true, false, false), /when it has one/);
});

// A poll redraws the classic panel: what the person was filling in stays.
// The new panels keep a form's fields in the component's own state, so a
// poll does not touch them; these keep testing the copied helpers.
// A field as the panel draws it, and a root to find fields in: enough of
// the DOM for the fields' values, caret and focus.
let focused = null;
function field(tag, props) {
  const f = { tagName: tag, type: "", value: "", checked: false, dataset: {}, ...props };
  f.focus = () => { focused = f; };
  if (tag !== "SELECT" && f.type !== "checkbox") {
    f.selectionStart = f.selectionEnd = f.value.length;
    f.setSelectionRange = (a, b) => { f.selectionStart = a; f.selectionEnd = b; };
  }
  return f;
}
const root = (fields) => ({ querySelectorAll: () => fields });
// the rule form as ruleForm draws it, fresh: nothing chosen
const ruleForm = () => [
  field("SELECT", { id: "rf-class", value: "" }), field("INPUT", { id: "rf-wf", type: "text", value: "" }),
  field("SELECT", { id: "rf-lv", value: "high" }), field("SELECT", { id: "rf-for", value: "2h" }),
  field("INPUT", { name: "writer", type: "text", value: "" }),
];

test("a rule half chosen survives a poll's redraw", () => {
  const before = ruleForm();
  const [cls, wf, lv] = before;
  // chosen by hand: a class, a level, a workflow being typed; the select has lost focus
  cls.value = "e2e"; markField({ target: cls });
  lv.value = "low"; markField({ target: lv });
  wf.value = "deploy-"; wf.selectionStart = wf.selectionEnd = 7; markField({ target: wf });
  focused = null;
  const kept = keepFields(root(before), wf);
  // the poll draws the form again, as new
  const after = ruleForm();
  putFields(root(after), kept);
  const [cls2, wf2, lv2, for2, writer2] = after;
  assert.equal(cls2.value, "e2e");
  assert.equal(lv2.value, "low");
  assert.equal(wf2.value, "deploy-");
  assert.equal(focused, wf2, "the field being typed in keeps the focus");
  assert.deepEqual([wf2.selectionStart, wf2.selectionEnd], [7, 7]);
  // fields nobody touched take what the new drawing says
  assert.equal(for2.value, "2h");
  assert.equal(writer2.value, "");
  // and stay marked, for the next poll
  assert.equal(keepFields(root(after), null).get("rf-class").value, "e2e");
});

test("fields not touched by hand follow the new drawing", () => {
  const before = ruleForm();
  before[3].value = "4h"; // set by the drawing, not marked
  const after = ruleForm();
  after[3].value = "1h";
  putFields(root(after), keepFields(root(before), null));
  assert.equal(after[3].value, "1h");
});

test("a rule that went through starts the form over", () => {
  const before = ruleForm();
  before[0].value = "e2e"; markField({ target: before[0] });
  clearFields(root(before));
  const after = ruleForm();
  putFields(root(after), keepFields(root(before), null));
  assert.equal(after[0].value, "");
});

test("only fields are marked, and only by their own events", () => {
  const button = { tagName: "BUTTON", dataset: {} };
  markField({ target: button });
  assert.equal(button.dataset.edited, undefined);
  markField(null);
  markField({});
});
