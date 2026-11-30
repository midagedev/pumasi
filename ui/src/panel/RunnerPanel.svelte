<script lang="ts">
  import { data, base } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { aheadOf, isReady, cpus, gb, ago } from "../legacy/util.js";
  import { aheadText } from "../lib/derive.ts";
  import { runnerWord } from "./parts.ts";
  import Facts from "../components/Facts.svelte";
  import Copyable from "../components/Copyable.svelte";
  import FindingCard from "../components/FindingCard.svelte";
  import History from "../components/History.svelte";
  let { id }: { id: string } = $props();
  const s = $derived(data.state!);
  const r = $derived(s.runners.find((x) => x.name === id)!);
  const held = $derived(r.heldMem || r.estMem || 0);
  const ahead = $derived(!!aheadOf(r));
  const ready = $derived(isReady(r));
  const title = $derived(r.job || (r.state === "starting" ? t("rp.starting") : r.state === "busy" ? t("rp.unnamed") : r.name));
  const state = $derived(r.state === "busy" ? t("rp.runningFor", { d: ago(r.ageSeconds) }) : ready ? t("rp.readyFor", { d: ago(r.ageSeconds) }) : runnerWord(r.state));
  const sizeFrom = $derived(ahead ? t("rp.from.ahead") : ready ? t("rp.from.ready") : r.estRuns ? t("rp.from.runs", { n: r.estRuns, c: cpus(r.estCpus), m: gb(r.estMem) }) : r.watched ? t("rp.from.watched") : t("rp.from.guess"));
  const curl = $derived(`curl -s '${base}api/job?runner=${encodeURIComponent(r.name)}'`);
</script>

<div data-runner={r.name}>
  <div class="kind">{t("rp.kindLabel")}</div>
  <h3>{title}</h3>
  <div class="note">{t("rp.where", { h: r.host, c: r.class, s: state })}</div>
  {#if ahead}<div class="why-big ready">{aheadText(r, held, s)}</div>
  {:else if ready}<div class="why-big ready">{t("rp.ready", { v: gb(held), c: r.class })} {r.givesWay ? t("rp.givesWay") : t("rp.warm")}</div>{/if}
  <Facts rows={[
    [t("rp.f.cpu"), `${cpus(r.cpuNow || 0)} / ${cpus(r.heldCpus || r.estCpus)}`],
    [t("rp.f.mem"), `${r.memBytes ? gb(r.memBytes) : "-"} / ${gb(held)}`],
    [t("rp.f.size"), sizeFrom],
    [t("rp.f.limit"), r.memLimit ? gb(r.memLimit) + ((r.memBytes || 0) > 0.9 * r.memLimit ? " — " + t("rp.close") : "") : "-"],
    [t("rp.f.runner"), r.name],
    [t("rp.f.slot"), r.slot || "-"],
  ]} />
  {#if r.estMem && (r.memBytes || 0) > r.estMem}<div class="note">{t("rp.over")}</div>{/if}
  <section>
    <h4>{t("p.history")}</h4>
    <History runner={r.name} job={r.job || ""} />
  </section>
  <section>
    <h4>{t("p.todo")}</h4>
    {#each data.findings.filter((f) => f.runner === r.name) as f, i (i)}<FindingCard {f} />{/each}
    <Copyable cmd={curl} why={t("rp.curlWhy")} />
  </section>
</div>
