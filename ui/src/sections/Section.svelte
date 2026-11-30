<script lang="ts">
  // A section of the Overview: a title, a short grey explanation after it, its body.
  import type { Snippet } from "svelte";
  let { id, title, explain, count, children }: { id: string; title: string; explain?: string; count?: string | number; children: Snippet } = $props();
</script>

<section {id} aria-labelledby={id + "-h"}>
  <h2 id={id + "-h"}>{title}{#if count !== undefined && count !== ""}<span class="count">{count}</span>{/if}</h2>
  {#if explain}<p class="ex">{explain}</p>{/if}
  <div class="body">{@render children()}</div>
</section>

<style>
  section { margin: 0 0 44px; }
  h2 { font-size: var(--fs-m); font-weight: 650; margin: 0; display: inline; }
  .count { margin-left: 8px; color: var(--muted); font-weight: 500; }
  .ex { display: inline; margin: 0 0 0 10px; color: var(--muted); font-size: var(--fs-s); }
  .body { margin-top: 12px; }
  @media (max-width: 640px) { .ex { display: block; margin: 2px 0 0; } }
</style>
