<script lang="ts">
  // The map: the classic dashboard's plant (iso.js, world.js, draw.js, drawn
  // as they are) under its HUD. Mounted once, at its first showing; while
  // another view is shown it draws nothing.
  /* eslint-disable @typescript-eslint/no-explicit-any */
  import "./map.css";
  import { onMount, untrack } from "svelte";
  import { View } from "../legacy/iso.js";
  import { World, HALL_D } from "../legacy/world.js";
  import { Scene } from "../legacy/draw.js";
  import { clamp, ease, rgb, ago, cpus, gb, plainReason, isReady, aheadOf, aheadMay, orList, expressRow } from "../legacy/util.js";
  import { data } from "../lib/data.svelte.ts";
  import { ui, look, select, mapHooks } from "../lib/ui.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { jobKey, waitRows, waitCounts, expressOf, type Sel } from "../lib/derive.ts";
  import Index from "./Index.svelte";
  import Alarms from "./Alarms.svelte";
  import Timeline from "./Timeline.svelte";
  import MapLegend from "./MapLegend.svelte";
  import CIWatch from "./CIWatch.svelte";

  let { shown }: { shown: boolean } = $props();
  let canvas: HTMLCanvasElement;
  let mini: HTMLCanvasElement;
  let miniBox: HTMLElement;
  let tip = $state<{ x: number; y: number; b: string; s: string } | null>(null);
  let over = $state(false);
  let dragging = $state(false);

  const params = new URLSearchParams(location.search);
  const seen = (() => { try { return localStorage.getItem("pumasi.legend") === "seen"; } catch { return false; } })();
  let legend = $state(params.get("legend") === "on" || (params.get("legend") !== "off" && !seen));

  let view: any, world: any, scene: any;
  let dirty = true, camAnim: any = null, looping = false, lastMini = 0;
  const now = () => performance.now() / 1000;
  const perf = ((window as any).__pumasiPerf = { draw: [] as number[], n: 0 });
  // what the canvas modules are given: plain objects, not the page's reactive state
  let plain: any = null;
  let sel: Sel | null = null;
  let prio: any = null;

  const label = $derived.by(() => {
    const s = data.state;
    if (!s) return t("map.label0");
    return t("map.label", { h: s.hosts.length, r: s.runners.length, w: waitCounts(s).waiting });
  });

  onMount(() => {
    view = new View(canvas);
    world = new World();
    scene = new Scene(view);
    scene.setTheme(look.theme);
    view.resize();
    mapHooks.focus = (s: Sel, instant?: boolean) => focus(s, instant);
    const kick = setInterval(() => { if (dirty && !looping) loop(); }, 100);
    const onResize = () => { view.resize(); dirty = true; loop(); };
    addEventListener("resize", onResize);
    const ro = new ResizeObserver(onResize);
    ro.observe(canvas);
    return () => { clearInterval(kick); removeEventListener("resize", onResize); ro.disconnect(); mapHooks.focus = null; };
  });

  // each read of the state: the world moves to it
  $effect(() => {
    void data.reads;
    const s0 = data.state;
    if (!s0 || !world) return;
    untrack(() => {
      const s = $state.snapshot(s0) as any;
      const going = new Set(waitRows(s).filter((r) => r._go).map(jobKey));
      for (const j of s.waitingJobs || []) j._go = going.has(jobKey(j));
      prio = data.prio ? $state.snapshot(data.prio) : null;
      plain = s;
      world.update(s, $state.snapshot(data.jobs), now(), { instant: !ui.motion, express: expressOf(prio, s, expressRow), mode: prio && prio.mode });
      if (!view.fitted && shown) { view.resize(); fit(true); }
      dirty = true;
      loop();
    });
  });
  $effect(() => { sel = ui.sel ? { ...ui.sel } : null; dirty = true; });
  $effect(() => { void ui.prioView; void ui.motion; dirty = true; if (world) loop(); });
  $effect(() => { const th = look.theme; if (scene) { scene.setTheme(th); miniBg = null; dirty = true; loop(); } });
  // shown again: the size may have changed while hidden
  $effect(() => {
    if (!shown || !view) return;
    untrack(() => {
      requestAnimationFrame(() => { view.resize(); if (!view.fitted && plain) fit(true); dirty = true; loop(); });
    });
  });
  let miniBg: any = null;

  function where(s: Sel): [number, number, number] | null {
    if (s.kind === "host") { const h = world.halls.find((x: any) => x.name === s.id); return h && [h.x0 + h.W / 2, h.y0 + h.D / 2, 0.9]; }
    if (s.kind === "class") { const l = world.lines.find((x: any) => x.name === s.id); return l && [l.x0 + 0.5, l.y0 + 3, 1.3]; }
    if (s.kind === "runner") { const m = world.machines.get(s.id); return m && [m.x, m.y, 1.6]; }
    if (s.kind === "job") { const c = [...world.crates.values()].find((c: any) => c.j && c.mode === "queue" && jobKey(c.j) === s.id) as any; return c && [c.x, c.y, 1.6]; }
    if (s.kind === "done") { const c = world.crates.get(s.id); return c && [c.x, c.y, 1.4]; }
    return null;
  }
  function focus(s: Sel, instant?: boolean) {
    if (!world) return;
    const w = where(s);
    if (!w) return;
    const [ix, iy] = view.iso(w[0], w[1], 0);
    // leave room for the panel on the right
    const panelW = view.w > 700 ? 200 : 0;
    const z = Math.max(view.cam.z, w[2]);
    const target = { x: ix + panelW / z, y: iy + (view.w > 700 ? 0 : (view.h * 0.22) / z), z };
    if (instant || !ui.motion) { Object.assign(view.cam, target); dirty = true; loop(); return; }
    camAnim = { from: { ...view.cam }, to: target, t0: performance.now() };
    loop();
  }
  function fit(instant?: boolean) {
    if (!world.bounds || !view.w) return;
    const b = { x0: world.trunk.x0, x1: world.shipArea.x1, y0: -1 - HALL_D - 1.5, y1: world.dock.y1 };
    const pts = [[b.x0, b.y0], [b.x1, b.y0], [b.x1, b.y1], [b.x0, b.y1]].map(([x, y]) => view.iso(x, y, 0));
    const top = view.iso(b.x0, b.y0, 4);
    const x0 = Math.min(...pts.map((p: number[]) => p[0])), x1 = Math.max(...pts.map((p: number[]) => p[0]));
    const y0 = Math.min(top[1], ...pts.map((p: number[]) => p[1])), y1 = Math.max(...pts.map((p: number[]) => p[1]));
    const wide = view.w > 900;
    // leave the left column alone (the map does not hide under what describes it),
    // and room above the halls for their gauges
    const idx = document.getElementById("index");
    const padL = wide && idx && idx.offsetParent ? idx.getBoundingClientRect().right - canvas.getBoundingClientRect().left + 8 : 6;
    const padR = wide ? 16 : 6, padT = wide ? 150 : view.w < 640 ? 140 : 96, padB = wide ? 40 : 50;
    let z = Math.min((view.w - padL - padR) / (x1 - x0), (view.h - padT - padB) / (y1 - y0));
    // a tall phone: the plant is a diagonal band; come closer so the halls read
    if (view.h > view.w * 1.3) z *= 2.1;
    z = clamp(z, 0.18, 1.6);
    const target = { x: (x0 + x1) / 2 - (padL - padR) / 2 / z, y: (y0 + y1) / 2 - (padT - padB) / 2 / z, z };
    if (instant || !ui.motion) Object.assign(view.cam, target);
    else camAnim = { from: { ...view.cam }, to: target, t0: performance.now() };
    view.fitted = true;
    dirty = true;
    loop();
  }
  function zoomAt(f: number, sx: number, sy: number) {
    const c = view.cam;
    const nz = clamp(c.z * f, 0.15, 3.5);
    const wx = (sx - view.w / 2) / c.z + c.x, wy = (sy - view.h / 2) / c.z + c.y;
    c.z = nz;
    c.x = wx - (sx - view.w / 2) / nz;
    c.y = wy - (sy - view.h / 2) / nz;
    camAnim = null;
    dirty = true;
    loop();
  }

  // ---------------------------------------------------------------- pointer
  const pointers = new Map<number, [number, number]>();
  let drag: { x: number; y: number; moved: number } | null = null, pinch: { d: number; z: number } | null = null;
  function down(e: PointerEvent) {
    canvas.setPointerCapture(e.pointerId);
    pointers.set(e.pointerId, [e.offsetX, e.offsetY]);
    if (pointers.size === 1) drag = { x: e.offsetX, y: e.offsetY, moved: 0 };
    if (pointers.size === 2) { const [a, b] = [...pointers.values()]; pinch = { d: Math.hypot(a[0] - b[0], a[1] - b[1]), z: view.cam.z }; drag = null; }
  }
  function move(e: PointerEvent) {
    if (pointers.has(e.pointerId)) pointers.set(e.pointerId, [e.offsetX, e.offsetY]);
    if (pinch && pointers.size === 2) {
      const [a, b] = [...pointers.values()];
      const d = Math.hypot(a[0] - b[0], a[1] - b[1]);
      zoomAt((pinch.z * d) / pinch.d / view.cam.z, (a[0] + b[0]) / 2, (a[1] + b[1]) / 2);
      return;
    }
    if (drag) {
      const dx = e.offsetX - drag.x, dy = e.offsetY - drag.y;
      drag.moved += Math.abs(dx) + Math.abs(dy);
      if (drag.moved > 4) {
        dragging = true;
        view.cam.x -= dx / view.cam.z; view.cam.y -= dy / view.cam.z;
        camAnim = null;
        dirty = true;
        loop();
      }
      drag.x = e.offsetX; drag.y = e.offsetY;
      return;
    }
    hover(e.offsetX, e.offsetY);
  }
  function up(e: PointerEvent) {
    pointers.delete(e.pointerId);
    if (pointers.size < 2) pinch = null;
    dragging = false;
    if (drag && drag.moved <= 4 && e.type === "pointerup") {
      const h = scene.pick(e.offsetX, e.offsetY);
      if (h) select({ kind: h.kind, id: h.id });
      else if (ui.sel) select(null);
    }
    drag = null;
  }
  function wheel(e: WheelEvent) {
    e.preventDefault();
    zoomAt(Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.offsetX, e.offsetY);
  }
  function hover(x: number, y: number) {
    const h = scene.pick(x, y);
    over = !!h;
    const text = h && tipText(h);
    tip = text ? { x: Math.min(x + 14, view.w - 300), y: y + 16, b: text[0], s: text[1] } : null;
  }
  // the tooltip: English sentences, like the canvas's own words
  function tipText(h: any): [string, string] | null {
    const s = plain;
    if (!s) return null;
    if (h.kind === "runner") {
      const r = s.runners.find((x: any) => x.name === h.id);
      if (!r) return null;
      const m = world.machines.get(r.name), held = r.heldMem || r.estMem;
      if (aheadOf(r)) {
        const M: any = aheadMay(s.runners, r, s.waitingJobs), one = M.expected.length === 1;
        return [`ahead: ${orList(M.jobs)}`, `started on ${r.host} to be up before ${orList(M.expected)} ${one ? "comes" : "come"}${M.after.length ? `, expected as ${orList(M.after)} ends` : ""}${M.waiting.length ? `; ${orList(M.waiting)} already ${M.waiting.length === 1 ? "waits" : "wait"}` : ""}${M.jobs.length > 1 ? "; it gets whichever GitHub hands it first" : ""}; holds ${gb(held)}, the largest job expected`];
      }
      if (r.state === "starting") return ["a runner starting", `class ${r.class} on ${r.host}`];
      if (isReady(r)) return [`ready: ${r.class}`, `up with no job yet on ${r.host}; holds ${gb(held)}, the largest recent ${r.class} job` + (r.givesWay ? "; steps aside for a waiting job of another class" : "; kept whatever waits")];
      const was = m && m.was ? ` (held ${gb(m.was.mem)} ${m.was.why === "ready" ? "while ready" : "while its size was watched"}, until its job's size was known)` : "";
      return [r.job || r.name, `running ${ago(r.ageSeconds)} on ${r.host} · uses ${cpus(r.cpuNow || 0)} and ${gb(r.memBytes || 0)} · holds ${gb(held)}${was}`];
    }
    if (h.kind === "job") { const c = world.crates.get(h.id); return c && c.j && [c.j.job || "a job", `waiting ${ago(c.j.waitedSeconds)}${c.j.position ? " · " + c.j.position + ". in line" : ""}${c.j.expedited ? " · expedited" : c.j.level ? " · " + c.j.level : ""} — ${plainReason(c.j.reason)}`]; }
    if (h.kind === "done") { const c = world.crates.get(h.id); return c && c.j && [c.j.job, `${({ ok: "finished ok", fail: "failed", oom: "out of memory", cancel: "cancelled" } as Record<string, string>)[c.result] || c.result} · on ${c.j.host}`]; }
    if (h.kind === "host") return [h.id, "a host: click for how full it is and what runs there"];
    if (h.kind === "class") return [h.id, "a class of runner: click for its waiting jobs and why they wait"];
    return null;
  }
  function key(e: KeyboardEvent) {
    if (!shown || !view) return;
    const el = e.target as HTMLElement;
    if (el.closest && el.closest("input,select,textarea")) return;
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const k = e.key, step = 60 / view.cam.z;
    if (k === "ArrowLeft") view.cam.x -= step;
    else if (k === "ArrowRight") view.cam.x += step;
    else if (k === "ArrowUp") view.cam.y -= step;
    else if (k === "ArrowDown") view.cam.y += step;
    else if (k === "+" || k === "=") zoomAt(1.25, view.w / 2, view.h / 2);
    else if (k === "-") zoomAt(0.8, view.w / 2, view.h / 2);
    else if (k === "0" || k === "f") fit();
    else return;
    dirty = true;
    loop();
  }

  // ---------------------------------------------------------------- minimap
  function miniXform() {
    const b = world.bounds;
    const pts = [[b.x0, b.y0], [b.x1, b.y0], [b.x1, b.y1], [b.x0, b.y1]].map(([x, y]) => view.iso(x, y));
    const x0 = Math.min(...pts.map((p: number[]) => p[0])), x1 = Math.max(...pts.map((p: number[]) => p[0])), y0 = Math.min(...pts.map((p: number[]) => p[1])), y1 = Math.max(...pts.map((p: number[]) => p[1]));
    const k = Math.min((mini.width - 8) / (x1 - x0), (mini.height - 8) / (y1 - y0));
    return { k, ox: (mini.width - (x1 - x0) * k) / 2 - x0 * k, oy: (mini.height - (y1 - y0) * k) / 2 - y0 * k };
  }
  function drawMinimap() {
    if (!world.bounds || !miniBox || miniBox.offsetParent === null) return;
    const mctx = mini.getContext("2d")!;
    const m = miniXform(), th = scene.th;
    const P = (x: number, y: number): [number, number] => { const [ix, iy] = view.iso(x, y); return [ix * m.k + m.ox, iy * m.k + m.oy]; };
    const quad = (x0: number, y0: number, x1: number, y1: number, fill: string) => {
      const a = P(x0, y0), b = P(x1, y0), c = P(x1, y1), d = P(x0, y1);
      mctx.beginPath(); mctx.moveTo(...a); mctx.lineTo(...b); mctx.lineTo(...c); mctx.lineTo(...d); mctx.closePath();
      mctx.fillStyle = fill; mctx.fill();
    };
    mctx.clearRect(0, 0, mini.width, mini.height);
    const b = world.bounds;
    quad(b.x0, b.y0, b.x1, b.y1, rgb(th.yard, 0.9));
    quad(world.trunk.x0, 0, world.trunk.x1, 2, rgb(th.dark));
    for (const h of world.halls) {
      const col = h.status === "down" ? th.bad : h.status === "closed" ? th.warn : h.status === "ok" ? th.floor : th.off;
      quad(h.x0, h.y0, h.x1, h.y1, rgb(col, h.status === "ok" ? 1 : 0.8));
    }
    for (const l of world.lines) quad(l.x0, l.y0, l.x0 + 1, l.y1, rgb(l.cls.color, 0.9));
    const sa = world.shipArea;
    quad(sa.x0, sa.y0, sa.x1, sa.y1, rgb(th.floor, 0.7));
    for (const mm of world.machines.values()) { const [x, y] = P(mm.x, mm.y); mctx.fillStyle = rgb(mm.cls.color); mctx.fillRect(x - 1.5, y - 1.5, 3, 3); }
    for (const c of world.crates.values()) { if (c.mode !== "queue") continue; const [x, y] = P(c.x, c.y); mctx.fillStyle = rgb(th.warn); mctx.fillRect(x - 1, y - 1, 2, 2); }
    // the view's corners on the ground
    const corners = [[0, 0], [view.w, 0], [view.w, view.h], [0, view.h]].map(([x, y]) => view.ground(x, y)).map(([x, y]: number[]) => P(x, y));
    mctx.beginPath(); corners.forEach((p, i) => (i ? mctx.lineTo(...p) : mctx.moveTo(...p))); mctx.closePath();
    mctx.strokeStyle = rgb(th.paint); mctx.lineWidth = 1.5; mctx.stroke();
  }
  function miniDown(e: PointerEvent) {
    if (!world.bounds) return;
    const go = (ev: PointerEvent) => {
      const r = mini.getBoundingClientRect();
      const m = miniXform();
      view.cam.x = ((ev.clientX - r.left) * (mini.width / r.width) - m.ox) / m.k;
      view.cam.y = ((ev.clientY - r.top) * (mini.height / r.height) - m.oy) / m.k;
      camAnim = null; dirty = true; loop();
    };
    go(e);
    mini.setPointerCapture(e.pointerId);
    mini.onpointermove = go;
    mini.onpointerup = () => { mini.onpointermove = null; };
  }

  // ---------------------------------------------------------------- frame loop
  function render() {
    const tt = now();
    if (camAnim) {
      const k = clamp((performance.now() - camAnim.t0) / 650, 0, 1), e = ease(k);
      for (const key of ["x", "y", "z"]) view.cam[key] = camAnim.from[key] + (camAnim.to[key] - camAnim.from[key]) * e;
      if (k >= 1) camAnim = null;
    }
    world.step(tt);
    const a = performance.now();
    scene.frame(world, tt, { motion: ui.motion, selected: sel, prioView: ui.prioView, mode: prio && prio.mode });
    perf.draw.push(performance.now() - a); if (perf.draw.length > 600) perf.draw.shift(); perf.n++;
    if (performance.now() - lastMini > 250 || miniBg === null) { drawMinimap(); lastMini = performance.now(); miniBg = 1; }
  }
  function loop() {
    if (looping || !world) return;
    looping = true;
    const tick = () => {
      const on = shown && !!plain;
      if (on && (ui.motion || dirty || camAnim)) { render(); dirty = false; }
      if (!on || (!ui.motion && !camAnim && !dirty)) { looping = false; return; }
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  }
  function runs() {
    // once the list has its rows, so the section is where it will stay
    setTimeout(() => document.getElementById("l-lines")?.scrollIntoView({ block: "start" }), 300);
  }
</script>

<svelte:window onkeydown={key} />

<!-- svelte-ignore a11y_no_interactive_element_to_noninteractive_role -->
<canvas id="scene" bind:this={canvas} class:drag={dragging} class:over role="img" aria-label={label}
  onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up} onpointerleave={() => (tip = null)} onwheel={wheel} ondblclick={(e) => zoomAt(1.6, e.offsetX, e.offsetY)}></canvas>
<Index onruns={runs} />
<Alarms />
<div id="hud-bottom">
  <div id="minimap" class="panelish" title={t("map.miniTitle")} bind:this={miniBox}><canvas bind:this={mini} width="220" height="124" aria-label={t("map.miniLabel")} onpointerdown={miniDown}></canvas></div>
  <Timeline />
  <MapLegend bind:open={legend} />
  <CIWatch />
  <div id="zoom" role="group" aria-label={t("map.zoom")}>
    <button type="button" id="legend-open" aria-label={t("lg.label")} title={t("lg.label")} aria-pressed={legend} onclick={() => (legend = !legend)}>?</button>
    <button type="button" data-zoom="in" aria-label={t("map.zoomIn")} onclick={() => zoomAt(1.3, view.w / 2, view.h / 2)}>+</button>
    <button type="button" data-zoom="out" aria-label={t("map.zoomOut")} onclick={() => zoomAt(0.77, view.w / 2, view.h / 2)}>−</button>
    <button type="button" data-zoom="fit" aria-label={t("map.fit")} onclick={() => fit()}>⤢</button>
  </div>
</div>
{#if tip}<div id="tip" role="tooltip" style="left:{tip.x}px;top:{tip.y}px"><b>{tip.b}</b><span>{tip.s}</span></div>{/if}
