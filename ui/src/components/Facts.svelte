<script lang="ts">
  // A panel's facts: label and value, the empty ones left out.
  import type { Snippet } from "svelte";
  type V = string | number | null | undefined | Snippet;
  let { rows }: { rows: [string, V][] } = $props();
  const shown = $derived(rows.filter(([, v]) => v !== undefined && v !== null && v !== ""));
</script>

<dl class="facts">
  {#each shown as [k, v] (k)}
    <dt>{k}</dt>
    <dd>{#if typeof v === "function"}{@render v()}{:else}{v}{/if}</dd>
  {/each}
</dl>
