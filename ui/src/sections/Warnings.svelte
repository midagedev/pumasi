<script lang="ts">
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import Section from "./Section.svelte";
  const ws = $derived(data.state!.warnings || []);
</script>

{#if ws.length}
  <Section id="warnings" title={t("sec.warnings")} explain={t("sec.warnings.ex")} count={ws.length}>
    <ul>{#each ws as w, i (i)}<li>{w}</li>{/each}</ul>
  </Section>
{/if}

<style>
  ul { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 6px; }
  li { background: var(--card); border: 1px solid var(--line); border-left: 3px solid var(--warn); border-radius: 6px; padding: 10px 14px; }
</style>
