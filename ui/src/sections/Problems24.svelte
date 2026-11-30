<script lang="ts">
  // Problems over 24 hours: a row per kind, a bar where each was open.
  import { data } from "../lib/data.svelte.ts";
  import { t, kindName, i18n } from "../lib/i18n.svelte.ts";
  import { clock, dur } from "../lib/format.ts";
  import { problemRows } from "../lib/timeline.ts";
  import Section from "./Section.svelte";

  const DAY = 86400000;
  let now = $state(Date.now());
  $effect(() => { const id = setInterval(() => (now = Date.now()), 30000); return () => clearInterval(id); });
  const rows = $derived(problemRows(data.state!.incidents || [], data.state!.recentIncidents || [], now));
  const x = (ms: number) => ((ms - (now - DAY)) / DAY) * 100;
  const ticks = $derived.by(() => {
    const out: number[] = [];
    const step = 3 * 3600000;
    for (let v = Math.ceil((now - DAY) / step) * step; v < now; v += step) out.push(v);
    return out;
  });
</script>

<Section id="p24" title={t("sec.p24")} explain={t("sec.p24.ex")}>
  {#if rows.length}
    <div class="grid">
      {#each rows as r (r.kind)}
        {@const open = r.spans.reduce((a, x) => a + (x.to - x.from), 0) / 1000}
        <div class="name" class:open={r.open}>{kindName(r.kind)}</div>
        <div class="track">
          {#each ticks as tk (tk)}<i class="grid-line" style="left:{x(tk)}%"></i>{/each}
          {#each r.spans as sp, i (i)}
            <span class="span" class:open={sp.open} style="left:{x(sp.from)}%;width:max(3px,{x(sp.to) - x(sp.from)}%)" title="{clock(sp.from, i18n.lang)}–{sp.open ? '' : clock(sp.to, i18n.lang)} · {dur((sp.to - sp.from) / 1000)}&#10;{sp.inc.detail}"></span>
          {/each}
        </div>
        <div class="tot">{t("sec.p24.times", { n: r.count }) + (open >= 1 ? " · " + dur(open) : "")}</div>
      {/each}
      <div></div>
      <div class="axis">{#each ticks as tk (tk)}<span style="left:{x(tk)}%">{clock(tk, i18n.lang)}</span>{/each}</div>
      <div></div>
    </div>
  {:else}
    <p class="none">{t("sec.p24.none")}</p>
  {/if}
</Section>

<style>
  .grid { display: grid; grid-template-columns: minmax(90px, max-content) 1fr max-content; gap: 6px 14px; align-items: center; background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 14px 16px 8px; }
  .name { font-size: var(--fs-s); white-space: nowrap; }
  .name.open { color: var(--bad); font-weight: 600; }
  .track { position: relative; height: 14px; background: var(--track); border-radius: 3px; }
  .grid-line { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--line-strong); opacity: 0.6; }
  .span { position: absolute; top: 2px; bottom: 2px; background: var(--other); border-radius: 2px; }
  .span.open { background: var(--bad); }
  .tot { font-size: var(--fs-s); color: var(--muted); white-space: nowrap; }
  .axis { position: relative; height: 16px; font-size: var(--fs-s); color: var(--faint); }
  @media (max-width: 640px) { .axis span:nth-child(even) { display: none; } }
  .axis span { position: absolute; transform: translateX(-50%); }
  .none { margin: 0; color: var(--muted); }
  @media (max-width: 640px) { .grid { grid-template-columns: max-content 1fr; } .tot { display: none; } .grid > div:nth-last-child(1) { display: none; } }
</style>
