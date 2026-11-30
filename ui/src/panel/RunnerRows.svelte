<script lang="ts">
  // Runners as rows to click: what each runs, or that it is ready or started ahead.
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { aheadOf, aheadJobs, isReady, gb } from "../legacy/util.js";
  import { runnerWord } from "./parts.ts";
  import type { Runner } from "../lib/types.ts";
  let { runners }: { runners: Runner[] } = $props();
  const s = $derived(data.state!);
</script>

{#if !runners.length}<div class="note">{t("p.none")}</div>
{:else}
  <ul class="rows">
    {#each runners as r (r.name)}
      <li><button type="button" data-runner={r.name} onclick={() => select({ kind: "runner", id: r.name })}>
        <span>{r.job || (aheadOf(r) ? t("rr.ahead", { j: aheadJobs(s.runners, r, s.waitingJobs) }) : isReady(r) ? t("rr.ready") : runnerWord(r.state))}</span>
        <span>{r.state === "starting" ? `${r.class} · ${t("rr.starting")}` : isReady(r) ? `${r.class} · ${t("rr.holds", { v: gb(r.heldMem || r.estMem) })}${r.givesWay ? " · " + t("rr.givesWay") : ""}` : `${r.class} · ${t("rr.uses", { u: gb(r.memBytes || 0), v: gb(r.heldMem || r.estMem) })}`}</span>
      </button></li>
    {/each}
  </ul>
{/if}
