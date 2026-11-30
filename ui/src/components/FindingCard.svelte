<script lang="ts">
  // A finding of api/explain: what is wrong or worth knowing, and the steps to take.
  import type { Finding } from "../lib/types.ts";
  import Copyable from "./Copyable.svelte";
  let { f }: { f: Finding } = $props();
</script>

<div class="finding {f.level}" data-kind={f.kind} data-host={f.host || undefined} data-class={f.class || undefined} data-runner={f.runner || undefined}>
  <div class="text">{f.text}</div>
  {#each f.next || [] as s, i (i)}
    {#if s.run}<Copyable cmd={s.run} where={s.where} why={s.why} />
    {:else if s.config}<Copyable cmd={s.config} where={s.where || "pumasi.yaml"} why={s.why} />
    {:else}<div class="note">{[s.where, s.why].filter(Boolean).join(" · ")}</div>{/if}
  {/each}
</div>
