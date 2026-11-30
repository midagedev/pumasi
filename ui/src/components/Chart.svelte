<script lang="ts">
  // One small line chart of the last 24 hours, y from zero.
  import { t } from "../lib/i18n.svelte.ts";
  let { title, lines, unit }: { title: string; lines: { name: string; values: number[]; color?: string }[]; unit: (v: number) => string } = $props();
  const W = 360, H = 120, L = 30, B = 16, T = 6;
  const colors = ["#e0a42e", "#2fb3a8", "#8a6be0", "#e0644f", "#4aa3e8", "#8cc43f"];
  const n = $derived(Math.max(0, ...lines.map((l) => l.values.length)));
  const max = $derived(Math.max(1, ...lines.flatMap((l) => l.values)));
  const x = (i: number) => L + ((W - L) * i) / Math.max(1, n - 1);
  const y = (v: number) => T + (H - T - B) * (1 - v / max);
  const path = (vs: number[]) => {
    let d = "", pen = false;
    vs.forEach((v, i) => { if (v < 0) { pen = false; return; } d += (pen ? "L" : "M") + x(i).toFixed(1) + " " + y(v).toFixed(1); pen = true; });
    return d;
  };
</script>

<div class="chart">
  <h3>{title}</h3>
  <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" role="img" aria-label={title}>
    <line x1={L} x2={W} y1={y(0)} y2={y(0)} stroke="var(--muted)" stroke-width="1" />
    <text x={L - 4} y={y(max) + 3} text-anchor="end">{unit(max)}</text>
    <text x={L - 4} y={y(0) + 3} text-anchor="end">0</text>
    <text x={L} y={H - 3} text-anchor="start">{t("ls.ago24")}</text>
    <text x={W} y={H - 3} text-anchor="end">{t("ls.now")}</text>
    {#each lines as l, k (l.name)}<path d={path(l.values)} fill="none" stroke={l.color || colors[k % colors.length]} stroke-width="1.5" vector-effect="non-scaling-stroke" />{/each}
  </svg>
  <div class="legend">{#each lines as l, k (l.name)}<span><i style="background:{l.color || colors[k % colors.length]}"></i>{l.name}</span>{/each}</div>
</div>

<style>
  h3 { font-size: 12px; font-weight: 500; margin: 0 0 4px; color: var(--muted); }
  svg { display: block; width: 100%; height: 120px; overflow: visible; }
  text { font-size: 10px; fill: var(--muted); }
  .legend { margin-top: 2px; }
</style>
