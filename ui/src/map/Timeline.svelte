<script lang="ts">
  // The last 24 hours under the map: jobs waiting, and a tick for each problem.
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { subjectOf } from "../lib/derive.ts";
  const W = 480, H = 64;
  const se = $derived(data.series);
  const s = $derived(data.state!);
  const m = $derived.by(() => {
    if (!se || !se.waiting || se.waiting.length < 2) return null;
    const n = se.waiting.length, max = Math.max(1, ...se.waiting);
    let d = `M0 ${H}`;
    se.waiting.forEach((v, i) => { d += ` L${((i / (n - 1)) * W).toFixed(1)} ${(H - 6 - (v / max) * (H - 22)).toFixed(1)}`; });
    d += ` L${W} ${H} Z`;
    const t0 = se.t[0] * 1000, t1 = se.t[n - 1] * 1000;
    const all = [...(s.recentIncidents || []).map((i) => [i, false] as const), ...s.incidents.map((i) => [i, true] as const)];
    const ticks = all.filter(([i]) => new Date(i.openedAt).getTime() >= t0).map(([i, open]) => ({
      i, x: Math.min(W - 2, ((new Date(i.openedAt).getTime() - t0) / (t1 - t0)) * W),
      col: open ? "#ff5252" : /restart|recovered/.test(i.kind) ? "#8f9cab" : i.kind === "job-waiting" || i.kind === "job-untaken" ? "#f0b429" : "#ff8a65",
    }));
    return { d, max, ticks, n: all.length };
  });
</script>

<div id="timeline" class="panelish" aria-label={t("tl.label")}>
  <div class="tl-head"><span>{t("tl.last24")}</span>{#if m}<span id="tl-legend">{t("tl.legend", { p: m.max, n: m.n })}</span>{/if}</div>
  <svg id="tl-svg" viewBox="0 0 {W} {H}" preserveAspectRatio="none">
    {#if m}
      <path d={m.d} fill="rgba(240,180,41,0.35)" stroke="#f0b429" stroke-width="1" vector-effect="non-scaling-stroke" />
      {#each m.ticks as k, n (n)}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <g style="cursor:pointer" onclick={() => { const sub = subjectOf(k.i, s, data.jobs); if (sub) select(sub); }}>
          <title>{clock(k.i.openedAt, i18n.lang)} {k.i.kind}: {k.i.detail}</title>
          <rect x={k.x - 1.2} y="2" width="2.4" height="12" fill={k.col} />
        </g>
      {/each}
    {/if}
  </svg>
</div>
