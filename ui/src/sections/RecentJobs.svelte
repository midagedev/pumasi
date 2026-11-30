<script lang="ts">
  // Recent jobs: the wait and the run of each, as bars on one scale.
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock, dur, gb, real } from "../lib/format.ts";
  import Section from "./Section.svelte";

  let all = $state(false);
  const done = $derived(data.jobs.filter((j) => j.job || real(j.startedAt)));
  const shown = $derived(all ? done : done.slice(0, 15));
  const scale = $derived(Math.max(60, ...done.map((j) => (j.waitSec || 0) + (j.runSec || 0))));
  const pct = (v: number) => (Math.max(0, v) / scale) * 100;
  const tone = (r: string, oom?: number) => ((oom || 0) > 0 || r === "failed" ? "bad" : r === "succeeded" ? "ok" : "other");
  const resWord = (r: string, oom?: number) => ((oom || 0) > 0 ? t("res.oom") : r === "succeeded" ? t("res.succeeded") : r === "failed" ? t("res.failed") : r === "canceled" ? t("res.canceled") : r || "–");
</script>

<Section id="recent" title={t("sec.recent")} explain={t("sec.recent.ex")}>
  {#if done.length}
    <div class="box">
      <div class="keys"><span><i class="w"></i>{t("job.waited")}</span><span><i class="r"></i>{t("job.ran")}</span></div>
      {#each shown as j, i (j.runner + i)}
        <div class="row">
          <div class="when muted">{real(j.finishedAt) ? clock(j.finishedAt!, i18n.lang) : clock(j.createdAt, i18n.lang)}</div>
          <div class="name"><span>{j.job || "–"}</span><span class="muted sub">{j.class} · {j.host}</span></div>
          <div class="res {tone(j.result, j.oomKills)}">{resWord(j.result, j.oomKills)}</div>
          <div class="bar" title="{t('job.waited')} {dur(j.waitSec)} · {t('job.ran')} {dur(j.runSec)}"><i class="w" style="width:{pct(j.waitSec)}%"></i><i class="r {tone(j.result, j.oomKills)}" style="width:{pct(j.runSec)}%"></i></div>
          <div class="d"><span class="muted">{dur(j.waitSec)}</span> · {dur(j.runSec)}</div>
          <div class="mem muted">{j.memWorkPeak || j.memPeak ? gb(j.memWorkPeak || j.memPeak) : ""}</div>
        </div>
      {/each}
      {#if done.length > 15}<button type="button" class="linkish more" onclick={() => (all = !all)}>{all ? t("job.less") : t("job.more", { n: done.length })}</button>{/if}
    </div>
  {:else}
    <p class="none">{t("sec.recent.none")}</p>
  {/if}
</Section>

<style>
  .box { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 12px 16px; }
  .keys { display: flex; gap: 14px; font-size: var(--fs-s); color: var(--muted); margin-bottom: 6px; }
  .keys i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: -1px; }
  .row { display: grid; grid-template-columns: 48px minmax(0, 2fr) 90px minmax(80px, 3fr) 110px 56px; gap: 12px; align-items: center; padding: 5px 0; border-bottom: 1px solid var(--line); font-size: var(--fs-s); }
  .row:last-of-type { border-bottom: 0; }
  .name { display: flex; flex-direction: column; min-width: 0; font-size: var(--fs); }
  .name span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .sub { font-size: var(--fs-s); }
  .res.ok { color: var(--muted); } .res.bad { color: var(--bad); font-weight: 600; } .res.other { color: var(--muted); }
  .bar { display: flex; height: 10px; background: var(--track); border-radius: 3px; overflow: hidden; }
  i.w { background: var(--warn); opacity: 0.75; }
  i.r { background: var(--ok); }
  i.r.bad { background: var(--bad); } i.r.other { background: var(--other); }
  .d { white-space: nowrap; text-align: right; }
  .mem { text-align: right; white-space: nowrap; }
  .more { margin-top: 8px; }
  .none { margin: 0; color: var(--muted); }
  @media (max-width: 640px) { .row { grid-template-columns: 44px 1fr auto; } .bar { grid-column: 2 / -1; } .d { grid-column: 2 / -1; text-align: left; } .mem, .res { display: none; } }
</style>
