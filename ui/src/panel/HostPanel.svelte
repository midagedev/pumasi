<script lang="ts">
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { hostLoad, cardGB, machineShare, cpus, gb, ago, isReady, GiB } from "../legacy/util.js";
  import { pressures } from "../lib/derive.ts";
  import { ZC, hostWord } from "./parts.ts";
  import Bar2 from "../components/Bar2.svelte";
  import Facts from "../components/Facts.svelte";
  import Copyable from "../components/Copyable.svelte";
  import FindingCard from "../components/FindingCard.svelte";
  import RunnerRows from "./RunnerRows.svelte";
  let { id }: { id: string } = $props();
  const s = $derived(data.state!);
  const h = $derived(s.hosts.find((x) => x.name === id)!);
  const L = $derived(hostLoad(h, s.runners));
  const runners = $derived(s.runners.filter((r) => r.host === h.name));
  const M = $derived(L.mem), C = $derived(L.cpu);
  const hgb = (b: number) => cardGB((b || 0) / GiB) + " GB"; // memory as the host's card writes it
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const parts = (p: any, f: (v: number) => string): [string, number, string, string][] => [
    [t("hp.busy"), p.held, ZC.held, f(p.held)],
    [t("hp.kept"), p.kept, ZC.kept, f(p.kept)],
    [t("hp.give"), p.give, ZC.give, f(p.give)],
    [t("hp.other"), p.other, ZC.others, p === M && machineShare(M) ? machineShare(M) + " GB" : f(p.other)],
    [t("hp.free"), p.free, ZC.free, f(p.free)],
  ];
  const readyN = $derived(runners.filter(isReady).length);
  const tone = $derived(L.tone as string);
</script>

<div data-host={h.name}>
  <div class="kind">{t("hp.kindLabel")}</div>
  <h3>{h.name}</h3>
  <div class="state {tone}">
    <span class="dot {tone}"></span> {hostWord(L.word)}{L.why ? ": " + L.why : ""}
    {#if C && M}<span class="note">{" · " + t("hp.finds", { c: cpus(C.room), m: gb(M.room) })}{M.give || C.give ? " " + t("hp.counting") : ""}</span>{/if}
  </div>
  {#if M}
    <section>
      <h4>{t("hp.mem", { v: hgb(M.free) })}{M.give ? " · " + t("hp.more", { v: hgb(M.give) }) : ""}</h4>
      <Bar2 parts={parts(M, hgb)} />
      <div class="note">{t("hp.memNote", { used: hgb(M.used), held: hgb(M.held + M.kept + M.give), ram: gb(h.memBytes || 0) })}{h.budgetMem ? " " + t("hp.lent", { v: gb(h.budgetMem) }) : ""}</div>
    </section>
  {/if}
  {#if C}
    <section>
      <h4>{t("hp.cpu", { v: cpus(C.free) })}{C.give ? " · " + t("hp.more", { v: cpus(C.give) }) : ""}</h4>
      <Bar2 parts={parts(C, cpus)} />
      <div class="note">{t("hp.cpuNote", { v: cpus(C.used) })}{L.share > 1 ? " " + t("hp.shared", { n: h.cpus, x: L.share, v: cpus(C.lend), p: s.limits?.psiCpu || 40 }) : ""}</div>
    </section>
  {/if}
  {#if readyN}<div class="note ready-note">{t("hp.ready", { n: readyN })}{L.giving ? " " + t("hp.giving", { n: L.giving }) : ""}</div>{/if}
  <section>
    <h4>{t("hp.runners", { n: runners.filter((r) => r.job).length, r: readyN })}</h4>
    <RunnerRows {runners} />
  </section>
  <Facts rows={[
    [t("hp.f.kind"), h.kind],
    [t("hp.f.os"), h.os || "-"],
    [t("hp.f.agent"), h.agent || "-"],
    [t("hp.f.heard"), h.seenSeconds === null || h.seenSeconds === undefined ? "-" : t("ago", { d: ago(h.seenSeconds) }) + " · " + Math.round(h.rttMs || 0) + "ms"],
    [t("hp.f.dropped"), h.lastDrop || "-"],
    [t("hp.f.shares"), h.budgetCpus || h.budgetMem ? t("hp.atMost", { c: h.budgetCpus ? cpus(h.budgetCpus) : t("hp.anyCpu"), m: h.budgetMem ? gb(h.budgetMem) : t("hp.anyMem") }) : t("hp.whatever")],
    [t("hp.f.pressure"), pressures(h, s.limits).map((p) => `${p.k} ${p.v.toFixed(1)}%` + (p.at ? ` / ${p.at}%` : "")).join(" · ") || "-"],
    [t("hp.f.disk"), h.diskFreePct === null || h.diskFreePct === undefined ? "-" : h.diskFreePct.toFixed(0) + "%" + (h.diskPath ? " " + t("hp.on", { p: h.diskPath }) : "")],
  ]} />
  <section>
    <h4>{t("p.todo")}</h4>
    {#each data.findings.filter((f) => f.host === h.name) as f, i (i)}<FindingCard {f} />{/each}
    <Copyable cmd="pumasi status" where={t("p.onController")} why={t("hp.statusWhy")} />
    <Copyable cmd="pumasi doctor" where={t("p.onHost", { h: h.name })} why={t("hp.doctorWhy")} />
  </section>
</div>
