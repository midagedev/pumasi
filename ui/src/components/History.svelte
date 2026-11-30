<script lang="ts">
  // A runner's placement decisions and the end of its log (GET api/job).
  import { API, atParam } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { gaveOther } from "../legacy/util.js";
  let { runner, job = "" }: { runner: string; job?: string } = $props();
  type D = { at: string; action: string; host?: string; reason: string };
  let got = $state<{ decisions: D[]; logTail: string } | null>(null);
  let failed = $state(false);
  $effect(() => {
    const r = runner;
    got = null;
    failed = false;
    fetch(API + "job?runner=" + encodeURIComponent(r) + atParam("&")).then((x) => x.json()).then((d) => { if (r === runner) got = d; }).catch(() => (failed = true));
  });
  const other = $derived(got ? gaveOther(got.decisions, job) : "");
</script>

{#if failed}<div class="err">{t("p.couldNotLoad")}</div>
{:else if !got}<div class="note">{t("app.loading")}</div>
{:else}
  {#if other}<div class="note" data-gave-other>{other}</div>{/if}
  <ol class="decisions">
    {#each got.decisions || [] as d, i (i)}<li>{clock(d.at, i18n.lang, true)}&nbsp; {d.action}{d.host ? " on " + d.host : ""}&nbsp; {d.reason}</li>{/each}
  </ol>
  <pre class="log">{got.logTail || t("p.noLog")}</pre>
{/if}
