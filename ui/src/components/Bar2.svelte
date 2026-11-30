<script lang="ts">
  // A stacked bar with its legend: [label, value, color, text].
  let { parts }: { parts: [string, number, string, string][] } = $props();
  const total = $derived(parts.reduce((a, p) => a + Math.max(0, p[1]), 0) || 1);
  const shown = $derived(parts.filter((p) => p[1] > 0));
</script>

<div class="bar2" role="img" aria-label={parts.map((p) => `${p[0]} ${p[3]}`).join(", ")}>
  {#each shown as p (p[0])}<i style="width:{(100 * p[1]) / total}%;background:{p[2]}" title="{p[0]} {p[3]}"></i>{/each}
</div>
<div class="legend">{#each shown as p (p[0])}<span><i style="background:{p[2]}"></i>{p[0]} {p[3]}</span>{/each}</div>
