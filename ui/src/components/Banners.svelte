<script lang="ts">
  // The controller not answering, and a mode other than normal: over the map,
  // at the top of the page in the other views.
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock, dur } from "../lib/format.ts";
  let { now, floating = false }: { now: number; floating?: boolean } = $props();
  const fresh = $derived(data.lastOK > 0 && now - data.lastOK < 10000);
  const m = $derived(data.prio && data.prio.mode);
  const on = $derived(!!(m && m.name && m.name !== "normal"));
</script>

{#if !fresh && data.lastOK}<div id="offline" class:floating role="status">{t("ban.offline")}</div>{/if}
{#if on}
  <div id="mode-banner" class:floating role="status"><span>{t("ban.mode", { m: m.name.toUpperCase() })}{m.until ? " " + t("ban.until", { t: clock(m.until, i18n.lang) }) + " · " + t("ban.left", { d: dur((new Date(m.until).getTime() - now) / 1000) }) : ""}</span></div>
{/if}

<style>
  div { margin: 12px auto 0; width: fit-content; max-width: calc(100% - 24px); padding: 6px 14px; border-radius: 6px; font-weight: 800; letter-spacing: 0.02em; text-align: center; }
  .floating { position: absolute; left: 50%; top: 12px; transform: translateX(-50%); z-index: 6; margin: 0; }
  #offline { background: var(--bad); color: #fff; }
  #mode-banner { background: repeating-linear-gradient(-45deg, #f0b429 0 12px, #1d1d1d 12px 24px); color: #fff; text-shadow: 0 1px 2px #000; border: 2px solid #f0b429; }
  #mode-banner.floating { top: 50px; }
  #mode-banner span { background: #1d1d1d; padding: 2px 8px; border-radius: 4px; }
</style>
