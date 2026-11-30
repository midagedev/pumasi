<script lang="ts">
  // Learned job sizes: what each job's next run is given, its last run and its largest marked.
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { gb, cores } from "../lib/format.ts";
  import Section from "./Section.svelte";

  let all = $state(false);
  const sizes = $derived((data.state!.sizes || []).slice().sort((a, b) => b.estMem - a.estMem));
  const shown = $derived(all ? sizes : sizes.slice(0, 12));
  const maxMem = $derived(Math.max(1, ...sizes.map((s) => Math.max(s.estMem, s.topMem || 0, s.over || 0))));
  const pct = (v: number | undefined) => ((v || 0) / maxMem) * 100;
</script>

<Section id="sizes" title={t("sec.sizes")} explain={t("sec.sizes.ex")} count={sizes.length || ""}>
  {#if sizes.length}
    <div class="box">
      <div class="keys"><span><i class="est"></i>{t("size.next")}</span><span><i class="mk last"></i>{t("size.last")}</span><span><i class="mk top"></i>{t("size.top")}</span></div>
      {#each shown as z (z.repo + z.workflow + z.job + (z.platform || ""))}
        <div class="row">
          <div class="name"><span>{z.job}</span><span class="muted wf">{z.workflow}{z.platform ? " · " + z.platform : ""}</span></div>
          <div class="bar" title="{cores(z.estCpus)} cpu / {gb(z.estMem)}">
            <i class="est" style="width:{pct(z.estMem)}%"></i>
            {#if z.lastMem}<i class="mk last" style="left:{pct(z.lastMem)}%"></i>{/if}
            {#if z.topMem}<i class="mk top" style="left:{pct(z.topMem)}%"></i>{/if}
          </div>
          <div class="v">{cores(z.estCpus)} cpu · {gb(z.estMem)}{#if z.over}<div class="warn">{t("size.limit", { v: gb(z.over) })}</div>{/if}</div>
          <div class="runs muted">{z.runs}</div>
        </div>
      {/each}
      {#if sizes.length > 12}<button type="button" class="linkish more" onclick={() => (all = !all)}>{all ? t("size.less") : t("size.more", { n: sizes.length })}</button>{/if}
    </div>
  {:else}
    <p class="none">{t("sec.sizes.none")}</p>
  {/if}
</Section>

<style>
  .box { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 12px 16px; }
  .keys { display: flex; gap: 14px; flex-wrap: wrap; font-size: var(--fs-s); color: var(--muted); margin-bottom: 6px; }
  .keys i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: -1px; position: static; }
  .row { display: grid; grid-template-columns: minmax(0, 2fr) minmax(80px, 3fr) 150px 32px; gap: 14px; align-items: center; padding: 6px 0; border-bottom: 1px solid var(--line); }
  .row:last-of-type { border-bottom: 0; }
  .name { display: flex; flex-direction: column; min-width: 0; }
  .name span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .wf { font-size: var(--fs-s); }
  .bar { position: relative; height: 10px; background: var(--track); border-radius: 3px; }
  .bar .est { position: absolute; left: 0; top: 0; bottom: 0; border-radius: 3px; }
  i.est { background: var(--run); opacity: 0.55; }
  .bar .mk { position: absolute; top: -3px; bottom: -3px; width: 2px; margin-left: -1px; }
  i.mk.last { background: var(--ink); }
  i.mk.top { background: var(--warn); }
  .keys i.mk { width: 3px; }
  .v { font-size: var(--fs-s); white-space: nowrap; }
  .v .warn { white-space: normal; }
  .runs { text-align: right; font-size: var(--fs-s); }
  .more { margin-top: 8px; }
  .none { margin: 0; color: var(--muted); }
  @media (max-width: 640px) { .row { grid-template-columns: 1fr 110px; } .bar { grid-column: 1 / -1; grid-row: 2; } .runs { display: none; } }
</style>
