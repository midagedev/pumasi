<script lang="ts">
  import { t } from "../lib/i18n.svelte.ts";
  let { colors }: { colors: Record<string, string> } = $props();
</script>

{#if Object.keys(colors).length}
  <div class="legend" aria-label={t("legend.classes")}>
    <span class="k">{t("legend.classes")}</span>
    {#each Object.entries(colors) as [name, c] (name)}<span class="c"><i style="background:{c}"></i>{name}</span>{/each}
  </div>
{/if}

<style>
  .legend { display: flex; flex-wrap: wrap; gap: 6px 16px; align-items: center; font-size: var(--fs-s); margin: 14px 0 40px; }
  .k { color: var(--muted); }
  i { display: inline-block; width: 12px; height: 8px; border-radius: 2px; margin-right: 6px; vertical-align: 0; }
</style>
