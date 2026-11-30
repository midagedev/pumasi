<script lang="ts">
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { ago, plainReason, expectText } from "../legacy/util.js";
  import { jobKey, waitRows, whyText, prioRow, runURL } from "../lib/derive.ts";
  import { ordinal } from "./parts.ts";
  import Lvl from "../components/Lvl.svelte";
  import Facts from "../components/Facts.svelte";
  import Copyable from "../components/Copyable.svelte";
  import ExpediteBox from "./ExpediteBox.svelte";
  let { id, expedite = false }: { id: string; expedite?: boolean } = $props();
  const s = $derived(data.state!);
  const j = $derived((s.waitingJobs || []).find((x) => jobKey(x) === id)!);
  const line = $derived(prioRow(j, data.prio));
  const level = $derived(j.expedited ? "expedite" : (line && line.level) || j.level || "normal");
  const run = $derived(runURL(j, s));
  const row = $derived(waitRows(s).find((x) => jobKey(x) === id));
  const go = $derived(!!(row && row._go));
  const pos = $derived(j.position || (line && line.position));
  const why = $derived.by(() => {
    const w = row ? whyText(row) : null;
    if (w && w.behind !== undefined) return t("jp.behind", { j: w.behind || t("jp.older"), c: w.cls || "" });
    return plainReason((line && line.waitingFor) || j.reason);
  });
</script>

<div data-job-id={j.githubJobId || undefined} data-run-id={j.runId || undefined} data-class={j.class}>
  <div class="kind">{t("jp.kindLabel")}</div>
  <h3>{j.job || t("jp.unnamed")}</h3>
  <div><Lvl level={level === "expedite" ? "expedite" : level} expedited={!!j.expedited} /> <span class="note">{go ? t("jp.startingNow", { d: ago(j.waitedSeconds) }) : t("jp.inLine", { o: ordinal(pos, i18n.lang), d: ago(j.waitedSeconds) })}</span></div>
  <div class="why-big">{go ? t("jp.go") : t("jp.why") + " " + why}</div>
  {#if j.expect && !go}<div class="eta-big">{t("jp.expected")} {expectText(j.expect, s.runners, j.job, s.waitingJobs || [])}</div>{/if}
  {#if !go}
    <section>
      <h4>{t("jp.sooner")}</h4>
      <ExpediteBox {j} press={expedite} />
    </section>
  {/if}
  <Facts rows={[
    [t("jp.f.class"), j.class],
    [t("jp.f.repo"), j.repo],
    [t("jp.f.workflow"), j.workflow],
    [t("jp.f.run"), run ? runLink : String(j.runId || "-")],
    [t("jp.f.place"), j.ranked || (line && line.why) || t("jp.byAge")],
    ...(go ? [] : [[t("jp.f.says"), (line && line.waitingFor) || j.reason || "-"] as [string, string]]),
  ]} />
  {#snippet runLink()}<a href={run} target="_blank" rel="noopener">{j.runId}</a>{/snippet}
  <section>
    <h4>{t("p.todo")}</h4>
    <Copyable cmd="pumasi priority" where={t("p.onController")} why={t("jp.prioWhy")} />
  </section>
</div>
