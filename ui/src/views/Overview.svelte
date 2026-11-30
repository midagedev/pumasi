<script lang="ts">
  // The Overview: a calm report of one controller, top to bottom.
  import { data } from "../lib/data.svelte.ts";
  import { i18n, t } from "../lib/i18n.svelte.ts";
  import Summary from "../sections/Summary.svelte";
  import Legend from "../sections/Legend.svelte";
  import ProblemsNow from "../sections/ProblemsNow.svelte";
  import Problems24 from "../sections/Problems24.svelte";
  import Warnings from "../sections/Warnings.svelte";
  import Lines from "../sections/Lines.svelte";
  import Hosts from "../sections/Hosts.svelte";
  import Waiting from "../sections/Waiting.svelte";
  import Overflow from "../sections/Overflow.svelte";
  import Last24 from "../sections/Last24.svelte";
  import JobTimeline from "../sections/JobTimeline.svelte";
  import Sizes from "../sections/Sizes.svelte";
  import RecentJobs from "../sections/RecentJobs.svelte";
  let { colors }: { colors: Record<string, string> } = $props();
  const s = $derived(data.state!);
</script>

<div class="page">
  {#if !s.controller}<p class="banner">{t("app.noController")}</p>{/if}
  <Summary {colors} />
  <Legend {colors} />
  <ProblemsNow />
  <Problems24 />
  <Warnings />
  <Lines />
  <Hosts {colors} />
  <Waiting {colors} />
  <Overflow {colors} />
  <Last24 />
  <JobTimeline />
  <Sizes />
  <RecentJobs />
  {#if i18n.lang !== "en"}<p class="foot muted">{t("app.goText")}</p>{/if}
</div>

<style>
  .page { max-width: 1280px; margin: 0 auto; padding: 24px 32px 56px; }
  .banner { background: var(--card); border: 1px solid var(--warn); border-radius: 6px; padding: 8px 12px; }
  .foot { font-size: var(--fs-s); }
  @media (max-width: 640px) { .page { padding: 16px 16px 40px; } }
</style>
