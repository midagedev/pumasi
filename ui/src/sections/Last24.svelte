<script lang="ts">
  // The last 24 hours: cores held by runners stacked by host, and the jobs waiting.
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock, cores } from "../lib/format.ts";
  import Section from "./Section.svelte";

  const HOSTC = ["#5b84b1", "#8fb07a", "#c99a5b", "#9a7fb5", "#5aa5a0", "#b9786f", "#8a8a7f"];
  const W = 960, H = 150, WH = 54;
  const s = $derived(data.series);
  const hosts = $derived(s ? Object.keys(s.hostCpus).sort() : []);
  const n = $derived(s?.t.length || 0);
  const stacks = $derived.by(() => {
    if (!s || !n) return { paths: [] as string[], max: 1 };
    const tops = new Array(n).fill(0);
    const layers: number[][] = [];
    for (const h of hosts) {
      const base = tops.slice();
      s.hostCpus[h].forEach((v, i) => (tops[i] += v || 0));
      layers.push(base, tops.slice());
    }
    const max = Math.max(1, ...tops);
    const x = (i: number) => (i / Math.max(1, n - 1)) * W;
    const y = (v: number) => H - (v / max) * (H - 6);
    const paths = hosts.map((_, k) => {
      const lo = layers[2 * k], hi = layers[2 * k + 1];
      const top = hi.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(" L");
      const bot = lo.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).reverse().join(" L");
      return `M${top} L${bot} Z`;
    });
    return { paths, max };
  });
  const wmax = $derived(Math.max(1, ...(s?.waiting || [0])));
  const wbars = $derived((s?.waiting || []).map((v, i) => ({ x: (i / Math.max(1, n)) * W, w: W / Math.max(1, n) - 1, h: (v / wmax) * (WH - 4), v })));
  // on whole three hours (UTC; whole local hours too where the zone is whole hours off)
  const ticks = $derived.by(() => {
    if (!s || n < 2) return [] as number[];
    const out: number[] = [];
    for (let v = Math.ceil(s.t[0] / 10800) * 10800; v <= s.t[n - 1]; v += 10800) out.push(v);
    return out;
  });
  const tx = (tt: number) => (s && n > 1 ? ((tt - s.t[0]) / Math.max(1, s.t[n - 1] - s.t[0])) * 100 : 0);
</script>

{#if s && n}
  <Section id="last24" title={t("sec.last24")} explain={t("sec.last24.ex")}>
    <div class="box">
      <div class="leg">
        <span class="muted">{t("chart.cpu")} · {t("chart.peak", { n: cores(stacks.max) })}</span>
        {#each hosts as h, k (h)}<span><i style="background:{HOSTC[k % HOSTC.length]}"></i>{h}</span>{/each}
      </div>
      <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" class="chart" role="img" aria-label={t("chart.cpu")}>
        {#each stacks.paths as d, k (k)}<path {d} fill={HOSTC[k % HOSTC.length]} opacity="0.85" />{/each}
      </svg>
      <div class="leg"><span class="muted">{t("chart.waiting")} · {t("chart.peak", { n: wmax })}</span></div>
      <svg viewBox="0 0 {W} {WH}" preserveAspectRatio="none" class="chart w" role="img" aria-label={t("chart.waiting")}>
        {#each wbars as b, i (i)}{#if b.v > 0}<rect x={b.x} y={WH - b.h} width={Math.max(1, b.w)} height={b.h} class="wb" />{/if}{/each}
      </svg>
      <div class="axis">{#each ticks as tt (tt)}<span style="left:{tx(tt)}%">{clock(tt * 1000, i18n.lang)}</span>{/each}</div>
    </div>
  </Section>
{/if}

<style>
  .box { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 12px 16px 6px; }
  .leg { display: flex; gap: 14px; flex-wrap: wrap; font-size: var(--fs-s); margin-bottom: 4px; }
  .leg i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: -1px; }
  .chart { display: block; width: 100%; height: 150px; margin-bottom: 10px; }
  .chart.w { height: 54px; margin-bottom: 2px; }
  .wb { fill: var(--warn); opacity: 0.8; }
  .axis { position: relative; height: 18px; font-size: var(--fs-s); color: var(--faint); }
  @media (max-width: 640px) { .axis span:nth-child(even) { display: none; } }
  .axis span { position: absolute; transform: translateX(-50%); white-space: nowrap; }
</style>
