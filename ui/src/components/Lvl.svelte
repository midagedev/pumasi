<script lang="ts">
  // A waiting job's level as a tag: expedited, with expedited (pulled along), high, low.
  import { t } from "../lib/i18n.svelte.ts";
  let { level, expedited = false }: { level?: string; expedited?: boolean } = $props();
  const k = $derived(expedited ? "expedite" : level || "normal");
</script>

{#if k !== "normal"}<span class="lvl {k}">{k === "expedite" ? (expedited ? t("lvl.expedited") : t("lvl.withExpedited")) : k === "high" ? t("lvl.high") : k === "low" ? t("lvl.low") : k}</span>{/if}
