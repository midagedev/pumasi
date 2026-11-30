<script lang="ts">
  // Waiting jobs as rows to click: level, name, place in line and wait.
  import { select } from "../lib/ui.svelte.ts";
  import { i18n } from "../lib/i18n.svelte.ts";
  import { jobKey } from "../lib/derive.ts";
  import { ago } from "../legacy/util.js";
  import { ordinal } from "./parts.ts";
  import Lvl from "../components/Lvl.svelte";
  import type { WaitingJob } from "../lib/types.ts";
  let { jobs }: { jobs: WaitingJob[] } = $props();
</script>

<ul class="rows">
  {#each jobs as j (jobKey(j))}
    <li><button type="button" data-job-id={j.githubJobId || undefined} data-run-id={j.runId} onclick={() => select({ kind: "job", id: jobKey(j) })}>
      <span><Lvl level={j.level} expedited={j.expedited} /> {j.job || "-"}</span>
      <span>{(j.position ? ordinal(j.position, i18n.lang) + " · " : "") + ago(j.waitedSeconds)}</span>
    </button></li>
  {/each}
</ul>
