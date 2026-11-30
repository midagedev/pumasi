<script lang="ts">
  // The page: a bar with the counts and the views, then the Overview, the Map
  // or the List, and the details of what is selected beside any of them.
  import { data, has } from "./lib/data.svelte.ts";
  import { i18n, t, setLang } from "./lib/i18n.svelte.ts";
  import { clock, dur } from "./lib/format.ts";
  import { ui, look, select, setView, togglePrio, toggleTheme, toggleMotion, openDeep, type View } from "./lib/ui.svelte.ts";
  import { waitCounts } from "./lib/derive.ts";
  import { classesOf } from "./legacy/world.js";
  import { rgb, isReady, moreProblems } from "./legacy/util.js";
  import Overview from "./views/Overview.svelte";
  import ListView from "./views/ListView.svelte";
  import MapView from "./map/MapView.svelte";
  import Panel from "./panel/Panel.svelte";
  import Banners from "./components/Banners.svelte";

  const embed = document.documentElement.classList.contains("embed");
  let now = $state(Date.now());
  $effect(() => { const id = setInterval(() => (now = Date.now()), 1000); return () => clearInterval(id); });
  $effect(() => { document.documentElement.lang = i18n.lang; });
  $effect(() => { document.documentElement.classList.toggle("still", !ui.motion); });
  $effect(() => { document.documentElement.classList.toggle("mapping", ui.view === "map"); });
  // a link's selection opens once there is a state to find it in
  $effect(() => { if (data.state) openDeep(); });

  const s = $derived(data.state);
  // the class colors the map paints, so the Overview's bars and the belts match
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const colors = $derived(Object.fromEntries((s ? classesOf(s) : []).map((c: any) => [c.name, rgb(c.color)])) as Record<string, string>);
  const fresh = $derived(data.lastOK > 0 && now - data.lastOK < 10000);
  const where = $derived((s?.url || "").replace(/^https?:\/\//, ""));
  const counts = $derived.by(() => {
    if (!s) return null;
    const { waiting, starting } = waitCounts(s);
    const problems = s.incidents.length + (s.warnings || []).length + moreProblems(s.incidents, data.findings).length;
    return { waiting, starting, problems, down: s.hosts.filter((h) => h.reachable === false).length, running: s.runners.filter((r) => r.job).length, ready: s.runners.filter(isReady).length };
  });
  const mode = $derived(data.prio && data.prio.mode && data.prio.mode.name !== "normal" ? data.prio.mode.name : "");
  const at = $derived.by(() => { void now; const f = (window as unknown as { __pumasiAt: () => number | null }).__pumasiAt; return f ? f() : null; });
  const status = $derived(!data.lastOK ? t("app.notAnswering") : fresh ? (at !== null ? t("app.replay", { s: Math.floor(at) }) : t("app.live", { t: clock(data.lastOK, i18n.lang, true) })) : t("app.notFor", { d: dur((now - data.lastOK) / 1000) }));
  // the classic dashboard, with this page's own query (embed, theme, lang …)
  const classic = (document.querySelector('meta[name="pumasi-classic"]')?.getAttribute("content") || "./classic/") + location.search;
  // the map is drawn from its first showing on, and kept while another view is shown
  let mapSeen = $state(ui.view === "map");
  $effect(() => { if (ui.view === "map") mapSeen = true; });

  // the bar's height: the map's stage and the panel start under it
  let bar: HTMLElement;
  $effect(() => {
    const set = () => document.documentElement.style.setProperty("--bar-h", bar.offsetHeight + "px");
    set();
    const ro = new ResizeObserver(set);
    ro.observe(bar);
    return () => ro.disconnect();
  });

  function key(e: KeyboardEvent) {
    const el = e.target as HTMLElement;
    if (el.closest && el.closest("input,select,textarea")) return;
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === "Escape" && ui.sel) select(null);
    else if (e.key === "p") togglePrio();
    else if (e.key === "l") setView(ui.view === "list" ? "map" : "list");
  }
  const views: [View, string][] = [["overview", "app.overview"], ["map", "app.map"], ["list", "app.list"]];
</script>

<svelte:window onkeydown={key} />

<header id="bar" bind:this={bar}>
  {#if !embed}<span class="brand">pumasi</span>{/if}
  {#if where}<span class="where" title={where}>{where}</span>{/if}
  {#if s?.demo}<span class="demo">{t("app.demo")}</span>{/if}
  {#if counts}
    <div class="counts" role="status" aria-live="polite">
      <span class="chip" class:bad={counts.down}><b>{s!.hosts.length}</b> {t("chip.hosts")}{counts.down ? " · " + t("chip.offline", { n: counts.down }) : ""}</span>
      <span class="chip"><b>{counts.running}</b> {t("chip.running")}{counts.ready ? " · " + t("chip.ready", { n: counts.ready }) : ""}</span>
      <span class="chip" class:warn={counts.waiting}><b>{counts.waiting}</b> {t("chip.waiting")}{counts.starting ? " · " + t("chip.starting", { n: counts.starting }) : ""}</span>
      <span class="chip opt" class:bad={counts.problems}><b>{counts.problems}</b> {t("chip.problems", { n: counts.problems })}</span>
    </div>
  {/if}
  <span class="updated" class:stale={!fresh}>{status}</span>
  <div class="tools" role="toolbar" aria-label={t("app.toolbar")}>
    <div class="seg" role="group" aria-label={t("app.views")}>
      {#each views as [v, k] (v)}<button type="button" data-view={v} aria-pressed={ui.view === v} onclick={() => setView(v)}>{t(k as "app.map")}</button>{/each}
    </div>
    <button id="prio" type="button" aria-pressed={ui.prioView} title={t("app.prioTitle")} onclick={togglePrio}>{t("app.prio")}</button>
    <button id="mode" type="button" class:on={!!mode} title={t("app.modeTitle")} onclick={() => select({ kind: "mode" })}>{mode ? t("app.modeOn", { m: mode }) : t("app.modeBtn")}</button>
    <button id="explain" type="button" title={t("app.explainTitle")} onclick={() => select({ kind: "explain" })} disabled={!!s && !has("explain")}>{t("app.explain")}</button>
    <button id="motion" type="button" aria-pressed={ui.motion} title={t("app.motionTitle")} onclick={toggleMotion}>{t("app.motion")}</button>
    <button id="theme" type="button" title={t("app.themeTitle")} onclick={toggleTheme}>{look.theme === "dark" ? t("app.light") : t("app.dark")}</button>
    <button id="lang" type="button" title={t("app.langTitle")} onclick={() => setLang(i18n.lang === "ko" ? "en" : "ko")}>{t("app.lang")}</button>
    <a class="classic" href={classic}>{t("app.classic")}</a>
  </div>
</header>

{#if !s}
  <p class="wait muted">{data.error ? t("app.notAnswering") : t("app.connecting")}</p>
{:else}
  {#if ui.view !== "map"}<Banners {now} />{/if}
  {#if ui.view === "overview"}<Overview {colors} />{/if}
  {#if ui.view === "list"}<ListView {colors} />{/if}
{/if}
{#if mapSeen && s}
  <div id="stage" hidden={ui.view !== "map"}>
    <MapView shown={ui.view === "map"} />
    <Banners {now} floating />
  </div>
{/if}
<Panel />

<style>
  #bar { position: sticky; top: 0; z-index: 20; display: flex; align-items: center; gap: 8px 10px; padding: 8px 12px; flex-wrap: wrap; background: var(--panel-solid); border-bottom: 1px solid var(--line-strong); }
  :global(.mapping) #bar { position: fixed; left: 0; right: 0; }
  .brand { font-weight: 800; letter-spacing: 0.02em; }
  .where { color: var(--muted); font-size: var(--fs-s); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0; max-width: 24vw; }
  .demo { background: var(--expedite); color: #fff; border-radius: 4px; padding: 1px 6px; font-size: 11px; font-weight: 800; text-transform: uppercase; letter-spacing: 0.06em; }
  .counts { display: flex; gap: 6px; flex-wrap: wrap; }
  .chip { display: inline-flex; align-items: center; gap: 5px; padding: 2px 8px; border-radius: 999px; border: 1px solid var(--line); background: var(--code); white-space: nowrap; font-size: var(--fs-s); }
  .chip b { font-weight: 800; }
  .chip.bad { border-color: var(--bad); color: var(--bad); }
  .chip.warn { border-color: var(--warn); color: var(--warn); }
  .updated { margin-left: auto; color: var(--muted); white-space: nowrap; font-size: var(--fs-s); }
  .updated.stale { color: var(--bad); font-weight: 700; }
  .tools { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
  .tools > button, .seg button { padding: 4px 9px; border-radius: 6px; border: 1px solid var(--line-strong); background: var(--code); font-size: var(--fs-s); font-weight: 600; }
  .tools > button:hover:not(:disabled), .seg button:hover { border-color: var(--ink); }
  .tools > button:disabled { opacity: 0.45; cursor: default; }
  .tools > button[aria-pressed="true"] { background: var(--accent); color: #111; border-color: var(--accent); }
  .seg { display: inline-flex; }
  .seg button { border-radius: 0; }
  .seg button:first-child { border-radius: 6px 0 0 6px; }
  .seg button:last-child { border-radius: 0 6px 6px 0; }
  .seg button + button { border-left: 0; }
  .seg button[aria-pressed="true"] { background: var(--ink); color: var(--bg); }
  #mode.on { background: var(--warn); color: #111; border-color: var(--warn); }
  .classic { font-size: var(--fs-s); white-space: nowrap; }
  .wait { padding: 24px 32px; }
  #stage { position: fixed; top: var(--bar-h); left: 0; right: 0; bottom: 0; }
  #stage[hidden] { display: none; }
  @media (max-width: 900px) { .where, .opt { display: none; } }
  @media (max-width: 640px) {
    #bar { padding: 6px 8px; gap: 6px; }
    .counts { order: 3; width: 100%; flex-wrap: nowrap; overflow-x: auto; }
    .updated { font-size: 11px; }
    .tools { order: 2; width: 100%; gap: 4px; }
    .tools > button, .seg button { padding: 3px 6px; font-size: 11px; }
    .classic { font-size: 11px; }
  }
</style>
