<script lang="ts">
  // The Overview: a calm report of one controller, top to bottom.
  import { data } from "./lib/data.svelte.ts";
  import { i18n, t, setLang } from "./lib/i18n.svelte.ts";
  import { clock, dur } from "./lib/format.ts";
  import { classColors } from "./lib/colors.ts";
  import Summary from "./sections/Summary.svelte";
  import Legend from "./sections/Legend.svelte";
  import ProblemsNow from "./sections/ProblemsNow.svelte";
  import Problems24 from "./sections/Problems24.svelte";
  import Warnings from "./sections/Warnings.svelte";
  import Lines from "./sections/Lines.svelte";
  import Hosts from "./sections/Hosts.svelte";
  import Waiting from "./sections/Waiting.svelte";
  import Overflow from "./sections/Overflow.svelte";
  import Last24 from "./sections/Last24.svelte";
  import JobTimeline from "./sections/JobTimeline.svelte";
  import Sizes from "./sections/Sizes.svelte";
  import RecentJobs from "./sections/RecentJobs.svelte";

  const embed = document.documentElement.classList.contains("embed");
  let now = $state(Date.now());
  $effect(() => { const id = setInterval(() => (now = Date.now()), 1000); return () => clearInterval(id); });
  $effect(() => { document.documentElement.lang = i18n.lang; });

  const s = $derived(data.state);
  const colors = $derived(classColors((s?.classes || []).map((c) => c.name).concat((s?.runners || []).map((r) => r.class)).filter((v, i, a) => a.indexOf(v) === i)));
  const stale = $derived(data.lastOK > 0 && now - data.lastOK > 15000);
  const where = $derived((s?.url || "").replace(/^https?:\/\//, ""));
  // the classic dashboard, with this page's own query (embed, theme, lang …)
  const classic = "../" + location.search;

  function theme() {
    const d = document.documentElement;
    const v = d.dataset.theme === "dark" ? "light" : "dark";
    d.dataset.theme = v;
    try { localStorage.setItem("pumasi.theme", v); } catch { /* this page only */ }
    const q = new URLSearchParams(location.search);
    if (q.has("theme")) { q.set("theme", v); history.replaceState(null, "", "?" + q.toString()); }
  }
</script>

<div class="page">
  <header>
    <div class="title">
      {#if !embed}<span class="brand">pumasi</span>{/if}
      <h1>{t("app.overview")}</h1>
      {#if where}<span class="muted where">{where}</span>{/if}
      {#if s?.demo}<span class="tag">{t("app.demo")}</span>{/if}
    </div>
    <div class="tools">
      {#if s?.mode && s.mode.name !== "normal"}<span class="tag warnTag">{s.mode.until ? t("app.modeUntil", { m: s.mode.name, t: clock(s.mode.until, i18n.lang) }) : t("app.mode", { m: s.mode.name })}</span>{/if}
      <span class="upd" class:bad={stale}>{data.lastOK ? (stale ? t("app.stale", { d: dur((now - data.lastOK) / 1000) }) : t("app.updated", { t: clock(data.lastOK, i18n.lang, true) })) : t("app.connecting")}</span>
      <button type="button" title={t("app.langTitle")} onclick={() => setLang(i18n.lang === "ko" ? "en" : "ko")}>{t("app.lang")}</button>
      <button type="button" title={t("app.themeTitle")} onclick={theme}>{t("app.theme")}</button>
      <a class="classic" href={classic}>{t("app.classic")}</a>
    </div>
  </header>

  {#if s}
    {#if !s.controller}<p class="banner">{t("app.noController")}</p>{/if}
    <Summary {colors} />
    <Legend {colors} />
    <ProblemsNow />
    <Problems24 />
    <Warnings />
    <Lines />
    <Hosts {colors} />
    <Waiting {colors} />
    <Overflow {colors} />
    <Last24 />
    <JobTimeline />
    <Sizes />
    <RecentJobs />
    {#if i18n.lang !== "en"}<p class="foot muted">{t("app.goText")}</p>{/if}
  {:else}
    <p class="muted">{data.error || t("app.connecting")}</p>
  {/if}
</div>

<style>
  .page { max-width: 1280px; margin: 0 auto; padding: 28px 32px 56px; }
  :global(.embed) .page { padding-top: 16px; }
  header { display: flex; align-items: flex-end; justify-content: space-between; gap: 12px 20px; flex-wrap: wrap; padding-bottom: 14px; margin-bottom: 20px; border-bottom: 2px solid var(--ink); }
  .title { display: flex; align-items: baseline; gap: 12px; flex-wrap: wrap; min-width: 0; }
  .brand { font-weight: 800; letter-spacing: 0.02em; color: var(--muted); }
  h1 { font-size: var(--fs-l); font-weight: 700; margin: 0; }
  .where { font-size: var(--fs-s); overflow-wrap: anywhere; }
  .tag { font-size: var(--fs-s); border: 1px solid var(--line-strong); border-radius: 4px; padding: 0 6px; color: var(--muted); }
  .warnTag { border-color: var(--warn); color: var(--warn); }
  .tools { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: var(--fs-s); }
  .upd { color: var(--muted); }
  .tools button { border: 1px solid var(--line-strong); background: var(--card); border-radius: 6px; padding: 3px 10px; font-size: var(--fs-s); }
  .tools button:hover { border-color: var(--ink); }
  .classic { font-size: var(--fs-s); }
  .banner { background: var(--card); border: 1px solid var(--warn); border-radius: 6px; padding: 8px 12px; }
  .foot { font-size: var(--fs-s); }
  @media (max-width: 640px) { .page { padding: 16px 16px 40px; } }
</style>
