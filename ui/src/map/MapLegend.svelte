<script lang="ts">
  // How to read the map: shown until "Got it", then a "?" away (?legend=on|off).
  import { t } from "../lib/i18n.svelte.ts";
  let { open = $bindable() }: { open: boolean } = $props();
  // **word** in a legend line is bold, as the terms the map's cards use
  const parts = (s: string) => s.split("**").map((x, i) => ({ x, b: i % 2 === 1 }));
  function gotIt() {
    open = false;
    try { localStorage.setItem("pumasi.legend", "seen"); } catch { /* this page only */ }
  }
</script>

{#if open}
  <aside id="legend" class="panelish" aria-label={t("lg.label")}>
    <div class="lg-head"><b>{t("lg.label")}</b><button id="legend-close" type="button" aria-label={t("lg.hide")} onclick={gotIt}>{t("lg.gotIt")}</button></div>
    <ul>
      <li><i class="ic hall"></i><span>{#each parts(t("lg.hall")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
      <li><i class="ic mach"></i><span>{#each parts(t("lg.mach")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
      <li><i class="ic ready"></i><span>{#each parts(t("lg.ready")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
      <li><i class="ic crate"></i><span>{#each parts(t("lg.crate")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
      <li><i class="ic belt"></i><span>{#each parts(t("lg.belt")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
      <li><i class="ic done"></i><span>{#each parts(t("lg.done")) as p, i (i)}{#if p.b}<b>{p.x}</b>{:else}{p.x}{/if}{/each}</span></li>
    </ul>
    <p>{t("lg.how")}</p>
  </aside>
{/if}
