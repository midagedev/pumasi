<script lang="ts">
  // The job timeline: each finished job a bar on its host's lanes, from its start to its end.
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock, dur, real } from "../lib/format.ts";
  import { lanes } from "../lib/timeline.ts";
  import Section from "./Section.svelte";

  const now = $derived(data.lastOK || Date.now());
  // from the earliest job shown, a day back at most and ten minutes at least
  const t0 = $derived.by(() => {
    const first = Math.min(now, ...data.jobs.filter((j) => real(j.startedAt)).map((j) => new Date(j.startedAt!).getTime()));
    const from = Math.max(now - 86400000, Math.min(now - 600000, first));
    return from - (now - from) * 0.02;
  });
  const rows = $derived(lanes(data.jobs, t0, now));
  const x = (ms: number) => ((ms - t0) / Math.max(1, now - t0)) * 100;
  const ticks = $derived.by(() => {
    const span = now - t0;
    const step = [5, 10, 15, 30, 60, 120, 180, 360].map((m) => m * 60000).find((s) => span / s <= 7) || 720 * 60000;
    const out: number[] = [];
    for (let v = Math.ceil(t0 / step) * step; v < now; v += step) out.push(v);
    return out;
  });
  const tone = (r: string, oom?: number) => ((oom || 0) > 0 ? "oom" : r === "succeeded" ? "ok" : r === "failed" ? "bad" : "other");
  const resWord = (r: string, oom?: number) => ((oom || 0) > 0 ? t("res.oom") : r === "succeeded" ? t("res.succeeded") : r === "failed" ? t("res.failed") : r === "canceled" ? t("res.canceled") : r || t("res.other"));
</script>

<Section id="jobtimeline" title={t("sec.timeline")} explain={t("sec.timeline.ex")}>
  {#if rows.length}
    <div class="box">
      <div class="keys">
        <span><i class="ok"></i>{t("res.succeeded")}</span><span><i class="bad"></i>{t("res.failed")}</span><span><i class="oom"></i>{t("res.oom")}</span><span><i class="other"></i>{t("res.canceled")}</span>
      </div>
      <div class="grid">
        {#each rows as r (r.host)}
          <div class="host">{r.host}</div>
          <div class="lanes" style="height:{r.lanes * 12 - 2}px">
            {#each ticks as tk (tk)}<i class="gl" style="left:{x(tk)}%"></i>{/each}
            {#each r.bars as b, i (i)}
              <span class="b {tone(b.job.result, b.job.oomKills)}" style="left:{x(b.from)}%;width:max(2px,{x(b.to) - x(b.from)}%);top:{b.lane * 12}px" title="{b.job.job} · {resWord(b.job.result, b.job.oomKills)} · {dur(b.job.runSec)} · {clock(b.from, i18n.lang)}"></span>
            {/each}
          </div>
        {/each}
        <div></div>
        <div class="axis">{#each ticks as tk (tk)}<span style="left:{x(tk)}%">{clock(tk, i18n.lang)}</span>{/each}</div>
      </div>
    </div>
  {:else}
    <p class="none">{t("sec.timeline.none")}</p>
  {/if}
</Section>

<style>
  .box { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 12px 16px 6px; }
  .keys { display: flex; gap: 14px; flex-wrap: wrap; font-size: var(--fs-s); color: var(--muted); margin-bottom: 8px; }
  .keys i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: -1px; }
  .grid { display: grid; grid-template-columns: minmax(70px, max-content) 1fr; gap: 8px 14px; align-items: start; }
  .host { font-size: var(--fs-s); white-space: nowrap; line-height: 10px; padding-top: 1px; }
  .lanes { position: relative; background: var(--track); border-radius: 3px; min-height: 10px; }
  .gl { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--line-strong); opacity: 0.6; }
  .b { position: absolute; height: 10px; border-radius: 2px; }
  .ok { background: var(--ok); } .bad { background: var(--bad); } .oom { background: #8e3b8a; } .other { background: var(--other); }
  .axis { position: relative; height: 16px; font-size: var(--fs-s); color: var(--faint); }
  @media (max-width: 640px) { .axis span:nth-child(even) { display: none; } }
  .axis span { position: absolute; transform: translateX(-50%); white-space: nowrap; }
  .none { margin: 0; color: var(--muted); }
</style>
