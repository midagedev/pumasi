<script lang="ts">
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { classesOf } from "../legacy/world.js";
  import { parseReason, plainReason, cpus, gb, gbn, dur, overflowWords, isReady } from "../legacy/util.js";
  import { ordinal } from "./parts.ts";
  import Facts from "../components/Facts.svelte";
  import Copyable from "../components/Copyable.svelte";
  import FindingCard from "../components/FindingCard.svelte";
  import RunnerRows from "./RunnerRows.svelte";
  import JobRows from "./JobRows.svelte";
  let { id }: { id: string } = $props();
  const s = $derived(data.state!);
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const c = $derived(classesOf(s).find((x: any) => x.name === id));
  const w = $derived((s.waiting || []).find((x) => x.class === id));
  const ov = $derived((s.overflow || []).find((o) => o.class === id));
  const jobs = $derived((s.waitingJobs || []).filter((j) => j.class === id));
  const runners = $derived(s.runners.filter((r) => r.class === id));
  const p = $derived(w ? parseReason(w.reason) : null);
  const back = $derived((s.takenBack || []).filter((j) => j.class === id));
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const shortBy = (hh: any) => [hh.short.cpu > 0 ? cpus(hh.short.cpu) : "", hh.short.mem > 0 ? gbn(hh.short.mem) : ""].filter(Boolean).join(" · ") || t("cp.justShort");
</script>

{#if c}
  <div data-class={c.name}>
    <div class="kind">{t("cp.kindLabel")}</div>
    <h3>{c.name}</h3>
    <div class="note">{t("cp.labels", { l: (c.labels || ["self-hosted", "pumasi-" + c.name]).join(", ") })}</div>
    <section>
      {#if w}
        <h4>{t("cp.waiting", { n: w.jobs, o: ordinal(w.order, i18n.lang) })}</h4>
        {#if w.priority}<div class="note">{w.priority}</div>{/if}
        <div class="why-big">{plainReason(w.reason)}</div>
        {#if p}
          <table>
            <thead><tr><th>{t("cp.host")}</th><th class="num">{t("cp.freeAt")}</th><th class="num">{t("cp.shortBy")}</th></tr></thead>
            <tbody>
              {#each p.hosts as hh (hh.name)}
                <tr data-host={hh.name}><td>{hh.name}</td><td class="num">{hh.closed ? (/^(down|unreach)/.test(hh.note) ? t("hw.offline") : hh.note) : `${cpus(hh.cpu)} · ${gbn(hh.mem)}`}</td><td class="num bad">{hh.closed ? "-" : shortBy(hh)}</td></tr>
              {/each}
            </tbody>
          </table>
        {/if}
      {:else}
        <h4>{t("cp.waitingNone")}</h4>
        <div class="note">{t("cp.nothing")}</div>
      {/if}
    </section>
    {#if jobs.length}<section><h4>{t("cp.jobs")}</h4><JobRows {jobs} /></section>{/if}
    <section>
      <h4>{t("hp.runners", { n: runners.filter((r) => r.job).length, r: runners.filter(isReady).length })}</h4>
      <RunnerRows {runners} />
    </section>
    <Facts rows={[
      [t("cp.f.os"), `${c.os || "linux"} / ${c.driver || "-"}` + (c.docker ? " · docker " + c.docker : "")],
      [t("cp.f.guess"), c.cpus ? `${cpus(c.cpus)} · ${gb(c.memory)}` : null],
      [t("cp.f.limit"), c.limitMem ? gb(c.limitMem) : null],
      [t("cp.f.hosts"), c.hosts && c.hosts.length ? c.hosts.join(", ") : t("cp.anyOs")],
      [t("cp.f.reserve"), c.reserve ? t("cp.reserve", { n: c.reserve }) : null],
      [t("cp.f.overflow"), ov ? `${overflowWords(ov)}${ov.after ? " · only while " + ov.after + " has no room" : ""}; GitHub gives the rest to fixed runners` : null],
      [t("cp.f.back"), back.length ? String(back.length) : null],
      [t("cp.f.max"), c.maxDurationSeconds ? dur(c.maxDurationSeconds) : null],
    ]} />
    <section>
      <h4>{t("p.todo")}</h4>
      {#each data.findings.filter((f) => f.class === c.name) as f, i (i)}<FindingCard {f} />{/each}
      <Copyable cmd="pumasi priority" where={t("p.onController")} why={t("cp.prioWhy")} />
    </section>
  </div>
{/if}
