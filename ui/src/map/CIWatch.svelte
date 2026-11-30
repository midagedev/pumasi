<script lang="ts">
  // CI watch under the map: one line, the rest on a click (kept open across visits).
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { ciModel, pctText } from "../lib/derive.ts";
  import CIBody from "../components/CIBody.svelte";
  let open = $state((() => { try { return localStorage.getItem("pumasi.ci") === "open"; } catch { return false; } })());
  const m = $derived(ciModel(data.trend, data.forecast, data.state));
  const top = $derived(m ? m.items.find((x) => x.kind === "slower" || x.kind === "bigger") || m.items[0] : null);
  function toggle() {
    open = !open;
    try { localStorage.setItem("pumasi.ci", open ? "open" : "closed"); } catch { /* this page only */ }
  }
</script>

{#if m}
  <aside id="ci" class="panelish" class:open aria-label={t("ci.label")}>
    <button id="ci-toggle" type="button" aria-expanded={open} aria-controls="ci-body" onclick={toggle}>
      <span class="ci-k">{t("ci.label")}</span>
      <span id="ci-head">
        {#if m.alarms.length}<span class="bad">{t("ci.crossed", { n: m.alarms.length })}</span>{/if}
        {#if top}{m.alarms.length ? " · " : ""}<span><b>{top.job}</b>{` ${top.metric === "memory" ? t("ci.memory") + " " : ""}${pctText(top.ratio)}` + (top.pr ? " " + t("ci.sinceRef", { r: "#" + top.pr }) : top.sha ? " " + t("ci.sinceRef", { r: top.sha.slice(0, 7) }) : "")}</span>{/if}
        {#if m.fill}{m.alarms.length || top ? " · " : ""}<span class="muted">{t("ci.fullIn", { w: m.fill.weeks })}</span>{/if}
      </span>
      <span class="ci-chev" aria-hidden="true"></span>
    </button>
    {#if open}<div id="ci-body"><CIBody {m} max={6} /></div>{/if}
  </aside>
{/if}
