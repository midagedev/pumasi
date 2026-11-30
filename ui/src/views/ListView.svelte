<script lang="ts">
  // The List: every fact the map shows, as tables (what an agent or a screen reader reads).
  /* eslint-disable @typescript-eslint/no-explicit-any */
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t, i18n, kindName } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { waitRows, whyText, jobKey, pressures, nearest, short, ciModel, jobURL } from "../lib/derive.ts";
  import { hostLoad, cpus, gb, cardGB, GiB, dur, ago, since, machineShare, restOf, isReady, aheadOf, aheadJobs, expectText } from "../legacy/util.js";
  import { ZC, hostWord, resWord, runnerWord, attention } from "../panel/parts.ts";
  import FindingCard from "../components/FindingCard.svelte";
  import Lvl from "../components/Lvl.svelte";
  import History from "../components/History.svelte";
  import CIBody from "../components/CIBody.svelte";
  import Chart from "../components/Chart.svelte";
  import Lines from "../sections/Lines.svelte";
  let { colors: _colors }: { colors: Record<string, string> } = $props();
  const s = $derived(data.state!);
  const fs = $derived(data.findings);
  const rows = $derived(waitRows(s));
  const why = (j: any) => { const w = whyText(j); return w.go ? t("idx.go") : w.behind !== undefined ? t("jp.behind", { j: w.behind || t("jp.older"), c: w.cls || "" }) : w.text || ""; };
  const hosts = $derived(s.hosts.map((h) => ({ h, L: hostLoad(h, s.runners) as any })));
  const tone = (L: any) => (L.tone === "ok" ? "muted" : L.tone === "ready" ? "ready" : L.tone === "bad" ? "bad" : "warn");
  const seg = (p: any) => [[p.held + p.kept, ZC.held], [p.give, ZC.give], [p.other, ZC.others], [p.free, ZC.free]].map(([v, c]) => ({ w: p.lend ? (100 * (v as number)) / p.lend : 0, c }));
  const back = (c: string) => (s.takenBack || []).filter((j) => j.class === c).length;
  // jobs GitHub holds for overflow classes' labels that no runner took (absent on an older controller)
  const untaken = $derived(s.untaken || []);
  const ghOf = (c: string) => untaken.filter((j) => j.class === c).length;
  const done = $derived(data.jobs.filter((j) => j.job || j.startedAt));
  let showAll = $state(false);
  let openJob = $state("");
  const seen = $derived.by(() => { const m: Record<string, number> = {}; for (const j of s.sizes || []) { const k = j.repo + "/" + j.workflow + "/" + j.job; m[k] = (m[k] || 0) + 1; } return m; });
  const named = (j: any) => (seen[j.repo + "/" + j.workflow + "/" + j.job] > 1 && j.platform ? `${j.job} (${j.platform})` : j.job);
  const sz = (c?: number, b?: number) => `${cpus(c || 0)} · ${gb(b || 0)}`;
  const incidents = $derived([...s.incidents.map((i) => [i, true] as const), ...(s.recentIncidents || []).slice().reverse().map((i) => [i, false] as const)]);
  const ci = $derived(ciModel(data.trend, data.forecast, s));
  const se = $derived(data.series);
  const hostsOf = $derived(se ? Object.keys(se.hostCpus || {}).sort() : []);
</script>

<main id="list">
  <section id="l-attention"><h2>{t("ls.attention")} <small>{attention(fs)}</small></h2>
    <p class="note">{t("ls.attentionNote")}</p>
    {#each fs as f, i (i)}<FindingCard {f} />{:else}<p class="empty">{t("ls.nothingAttention")}</p>{/each}
  </section>

  <section><h2>{t("ls.waiting")} <small>{t("ls.waitingSub")}</small></h2>
    {#if rows.length}
      <div class="scroll"><table id="l-jobs"><thead><tr><th class="num">#</th><th>{t("ls.job")}</th><th>{t("ls.class")}</th><th>{t("ls.level")}</th><th class="num">{t("ls.waited")}</th><th>{t("ls.whyWhen")}</th><th class="opt">{t("ls.workflow")}</th></tr></thead>
        <tbody>{#each rows as j (jobKey(j))}
          <tr data-job-id={j.githubJobId || undefined} data-run-id={j.runId} data-class={j.class} onclick={() => select({ kind: "job", id: jobKey(j) })}>
            <td class="num">{j.position || "-"}</td><td>{j.job || "-"}</td><td>{j.class}</td><td><Lvl level={j.level} expedited={!!j.expedited} /></td><td class="num">{ago(j.waitedSeconds)}</td>
            <td class="wrap">{why(j)}{#if j.expect && !j._go}<div class="eta">{expectText(j.expect, s.runners, j.job, s.waitingJobs || [])}</div>{/if}</td><td class="opt muted">{j.workflow || "-"}</td>
          </tr>{/each}</tbody></table></div>
    {:else}<p class="empty">{t("ls.noWaiting")}</p>{/if}
  </section>

  {#if untaken.length || s.untakenNote || s.untakenAt}
    <section id="l-untaken"><h2>{t("unt.list")} <small>{t("unt.listSub") + (s.untakenAt ? " · " + t("unt.asOf", { t: clock(s.untakenAt, i18n.lang) }) : "")}</small></h2>
      <p class="note">{t("unt.ex")}</p>
      {#if s.untakenNote}<p class="note warnote">{s.untakenNote}</p>{/if}
      {#if untaken.length}
        <div class="scroll"><table id="l-untaken-jobs"><thead><tr><th>{t("ls.job")}</th><th>{t("ls.workflow")}</th><th class="opt">{t("unt.labels")}</th><th>{t("unt.classes")}</th><th class="num">{t("ls.waited")}</th><th></th></tr></thead>
          <tbody>{#each untaken as j, i (i)}
            {@const u = jobURL(j)}
            <tr class="plain" data-job-id={j.githubJobId || undefined} data-run-id={j.runId} data-class={j.class}>
              <td>{j.job || "-"}</td><td class="muted">{j.workflow || "-"}</td><td class="opt muted">{(j.labels || []).join(", ") || "-"}</td>
              <td>{(j.classes && j.classes.length ? j.classes : [j.class]).join(", ")}</td><td class="num">{ago(j.waitedSeconds || 0)}</td>
              <td>{#if u}<a href={u} target="_blank" rel="noopener noreferrer">{t("unt.open")}</a>{/if}</td>
            </tr>{/each}</tbody></table></div>
      {:else}<p class="empty">{t("unt.none")}</p>{/if}
    </section>
  {/if}

  <div id="l-lines"><Lines /></div>

  <section><h2>{t("ls.hosts")} <small>{t("ls.hostsSub")}</small></h2>
    <div class="scroll"><table id="l-hosts"><thead><tr><th>{t("ls.host")}</th><th>{t("ls.state")}</th><th class="num">{t("ls.freeNow")}</th><th>{t("ls.memory")}</th><th>CPU</th><th class="num">{t("ls.runners")}</th><th class="opt">{t("ls.kind")}</th><th class="num opt">{t("ls.pressure")}</th><th class="num opt">{t("ls.disk")}</th><th class="num opt">{t("ls.seen")}</th><th class="opt">{t("ls.lastDrop")}</th></tr></thead>
      <tbody>{#each hosts as { h, L } (h.name)}
        {@const M = L.mem}
        {@const C = L.cpu}
        <tr data-host={h.name} onclick={() => select({ kind: "host", id: h.name })}>
          <td>{h.name}</td><td class={tone(L)}>{hostWord(L.word) + (L.why ? ": " + L.why : "")}</td>
          <td class="num">{C && M ? `${cpus(C.free)} · ${cardGB(M.free / GiB)} GB` : "-"}</td>
          <td>{#if M}<span class="mbar">{#each seg(M) as p, i (i)}<i style="width:{p.w}%;background:{p.c}"></i>{/each}</span>{t("lh.held", { v: cardGB((M.held + M.kept + M.give) / GiB) }) + (M.give ? " " + t("lh.give", { v: cardGB(M.give / GiB) }) : "") + " · " + t("lh.used", { v: cardGB(M.used / GiB) }) + (machineShare(M) ? " · " + t("lh.other", { v: machineShare(M) }) : "") + " · " + t("lh.of", { v: cardGB(M.lend / GiB) + " GB" }) + (h.budgetMem && h.budgetMem < (h.memBytes || 0) ? " " + t("lh.lentRam", { v: gb(h.memBytes) }) : "")}{:else}-{/if}</td>
          <td>{#if C}<span class="mbar">{#each seg(C) as p, i (i)}<i style="width:{p.w}%;background:{p.c}"></i>{/each}</span>{t("lh.held", { v: short(C.held + C.kept + C.give) }) + (C.give ? " " + t("lh.give", { v: short(C.give) }) : "") + " · " + t("lh.used", { v: short(C.used) }) + (restOf(short(C.lend), short(C.held + C.kept + C.give), short(C.free)) ? " · " + t("lh.other", { v: restOf(short(C.lend), short(C.held + C.kept + C.give), short(C.free)) }) : "") + " · " + t("lh.of", { v: short(C.lend) }) + (L.share > 1 ? ` (${h.cpus}×${L.share})` : h.budgetCpus && h.budgetCpus < (h.cpus || 0) ? " " + t("lh.lentCores", { n: h.cpus || 0 }) : "")}{:else}-{/if}</td>
          <td class="num">{h.runners + (L.ready ? " " + t("ls.nReady", { n: L.ready }) : "")}</td><td class="opt muted">{h.kind + " · " + (h.os || "-")}</td>
          <td class="num opt">{nearest(pressures(h, s.limits))}</td><td class="num opt">{h.diskFreePct === null || h.diskFreePct === undefined ? "-" : h.diskFreePct.toFixed(0) + "%"}</td>
          <td class="num opt">{h.seenSeconds === null || h.seenSeconds === undefined ? "-" : t("ago", { d: dur(h.seenSeconds) })}</td><td class="opt muted">{h.lastDrop || "-"}</td>
        </tr>{/each}</tbody></table></div>
  </section>

  <section><h2>{t("ls.runnersH")}</h2>
    {#if s.runners.length}
      <div class="scroll"><table id="l-runners"><thead><tr><th>{t("ls.runner")}</th><th>{t("ls.class")}</th><th>{t("ls.host")}</th><th>{t("ls.state")}</th><th>{t("ls.job")}</th><th class="num">{t("ls.cpuNow")}</th><th>{t("ls.memNow")}</th><th class="num opt">{t("ls.age")}</th></tr></thead>
        <tbody>{#each s.runners as r (r.name)}
          {@const held = r.heldMem || r.estMem || 0}
          <tr data-runner={r.name} data-class={r.class} data-host={r.host} onclick={() => select({ kind: "runner", id: r.name })}>
            <td>{r.name}</td><td>{r.class}</td><td>{r.host}</td>
            <td class={isReady(r) || aheadOf(r) ? "ready" : "muted"}>{aheadOf(r) ? t("ls.ahead") + (r.state === "starting" ? " · " + t("rr.starting") : "") : isReady(r) ? t("rr.ready") + (r.givesWay ? " · " + t("rr.givesWay") : "") : runnerWord(r.state)}</td>
            <td>{r.job || (aheadOf(r) ? t("ls.mayGet", { j: aheadJobs(s.runners, r, s.waitingJobs) }) : "-")}</td>
            <td class="num">{(r.cpuNow || 0).toFixed(1)} / {(r.heldCpus || r.estCpus || 0).toFixed(1)}</td>
            <td><span class="mbar"><i style="width:{held ? (100 * (r.memBytes || 0)) / held : 0}%;background:{(r.memBytes || 0) > (r.estMem || 0) ? '#f0b429' : '#40c8be'}"></i></span>{`${r.memBytes ? gb(r.memBytes) : "-"} / ${gb(held)}`}{aheadOf(r) ? " " + t("ls.sz.ahead") : isReady(r) ? " " + t("ls.sz.ready") : r.state === "starting" || r.estRuns ? "" : r.watched ? " " + t("ls.sz.watched") : " " + t("ls.sz.guess")}</td>
            <td class="num opt">{dur(r.ageSeconds)}</td>
          </tr>{/each}</tbody></table></div>
    {:else}<p class="empty">{t("ls.noRunners")}</p>{/if}
  </section>

  <section><h2>{t("ls.overflow")} <small>{t("ls.overflowSub")}</small></h2>
    {#if (s.overflow || []).length}
      <div class="scroll"><table id="l-overflow"><thead><tr><th>{t("ls.class")}</th><th class="num">{t("ls.roomFor")}</th><th class="num">{t("ls.has")}</th><th>{t("ls.onlyAfter")}</th><th class="num">{t("ls.back")}</th>{#if s.untaken !== undefined}<th class="num">{t("ovf.github")}</th>{/if}</tr></thead>
        <tbody>{#each s.overflow || [] as o (o.class)}<tr data-class={o.class} onclick={() => select({ kind: "class", id: o.class })}><td>{o.class}</td><td class="num">{o.take}</td><td class="num">{o.held}</td><td>{o.after || "-"}</td><td class="num">{back(o.class)}</td>{#if s.untaken !== undefined}<td class="num" class:warn={ghOf(o.class) > 0}>{ghOf(o.class)}</td>{/if}</tr>{/each}</tbody></table></div>
    {:else}<p class="empty">{t("ls.noOverflow")}</p>{/if}
  </section>

  <section><h2>{t("ls.recent")}</h2>
    <div class="scroll"><table id="l-recent"><thead><tr><th>{t("ls.finished")}</th><th>{t("ls.job")}</th><th>{t("ls.result")}</th><th class="opt">{t("ls.class")}</th><th>{t("ls.host")}</th><th class="num opt">{t("ls.waited")}</th><th class="num">{t("ls.ran")}</th><th class="num">{t("ls.peakEst")}</th></tr></thead>
      <tbody>{#each showAll ? done : done.slice(0, 15) as j (j.runner + (j.finishedAt || j.createdAt))}
        <tr class="job" data-runner={j.runner} data-class={j.class} data-host={j.host} onclick={() => (openJob = openJob === j.runner ? "" : j.runner)}>
          <td class="muted">{clock(j.finishedAt || j.createdAt, i18n.lang, true)}</td><td>{j.job || t("dp.unnamed")}</td>
          <td class={j.result === "succeeded" ? "muted" : "bad"}>{j.result || j.oomKills ? resWord(j.result, j.oomKills) : j.state}</td><td class="opt">{j.class}</td><td>{j.host}</td>
          <td class="num opt">{j.startedAt && j.job ? dur(j.waitSec) : "-"}</td><td class="num">{j.finishedAt && j.startedAt ? dur(j.runSec) : "-"}</td>
          <td class="num">{j.memWorkPeak || j.memPeak ? gb(j.memWorkPeak || j.memPeak) + (j.estMem ? " / " + t("ls.expected") + " " + gb(j.estMem) : "") : "-"}</td>
        </tr>
        {#if openJob === j.runner}<tr class="detail"><td colspan="8"><History runner={j.runner} job={j.job || ""} /></td></tr>{/if}
      {/each}</tbody></table></div>
    {#if done.length > 15}<button id="recent-more" type="button" class="link" onclick={() => (showAll = !showAll)}>{showAll ? t("ls.fewer") : t("ls.all", { n: done.length })}</button>{/if}
  </section>

  <section><h2>{t("ls.sizes")}</h2>
    <div class="scroll"><table id="l-sizes"><thead><tr><th>{t("ls.job")}</th><th class="opt">{t("ls.workflow")}</th><th class="num">{t("ls.nextGets")}</th><th class="num">{t("ls.lastUsed")}</th><th class="num opt">{t("ls.largest")}</th><th class="num">{t("ls.runs")}</th></tr></thead>
      <tbody>{#each s.sizes || [] as j, i (i)}<tr><td>{named(j)}</td><td class="muted opt">{j.workflow}</td><td class="num">{sz(j.estCpus, j.estMem) + (j.over ? " " + t("ls.itsLimit", { v: gb(j.over) }) : "")}</td><td class="num">{sz(j.lastCpus, j.lastMem)}</td><td class="num opt">{sz(j.topCpus, j.topMem)}</td><td class="num">{j.runs}</td></tr>{/each}</tbody></table></div>
  </section>

  {#if ci}<section id="l-ci"><h2>{t("ci.label")} <small>GET api/trend · api/forecast</small></h2><div class="ci-body"><CIBody m={ci} max={12} /></div></section>{/if}

  <section><h2>{t("ls.problems")} <small>{t("ls.problemsSub")}</small></h2>
    <ul id="l-incidents" class="incidents">
      {#each incidents as [i, open], n (n)}<li class:open data-kind={i.kind}><b>{kindName(i.kind)}</b> {i.detail}<span class="muted">{open ? "  " + t("since", { d: dur(since(i.openedAt)) }) : `  ${clock(i.openedAt, i18n.lang)}${i.resolvedAt ? " – " + clock(i.resolvedAt, i18n.lang) : ""}`}</span></li>
      {:else}<li class="muted">{t("p.none")}</li>{/each}
    </ul>
  </section>

  {#if se}
    <section><h2>{t("sec.last24")}</h2>
      <div id="charts">
        <Chart title={t("ls.chartCpu")} lines={hostsOf.map((h) => ({ name: h, values: se.hostCpus[h] }))} unit={(v) => String(Math.round(v))} />
        <Chart title={t("chart.waiting")} lines={[{ name: t("ls.waitingLine"), values: se.waiting, color: "#f0b429" }]} unit={(v) => String(Math.round(v))} />
        <Chart title={t("ls.chartWait")} lines={[{ name: t("ls.medianWait"), values: se.waitMedianSec || [], color: "#f0b429" }]} unit={dur} />
      </div>
    </section>
  {/if}

  <section><h2>{t("ls.asText")} <small>GET api/explain</small></h2><pre id="l-explain" class="explain">{data.explainText}</pre></section>
</main>

<style>
  #list { max-width: 1280px; margin: 0 auto; padding: 20px 32px 60px; }
  section, #l-lines { margin: 0 0 30px; }
  h2 { font-size: var(--fs-m); font-weight: 650; margin: 0 0 8px; }
  h2 small { font-size: var(--fs-s); font-weight: 400; color: var(--muted); margin-left: 8px; }
  .scroll { overflow-x: auto; }
  tbody tr { cursor: pointer; }
  tbody tr:hover td { background: var(--code); }
  td.wrap { white-space: normal; min-width: 260px; }
  td.ready { color: var(--ready); }
  .eta { color: var(--ok); font-size: 12px; }
  .empty { color: var(--muted); margin: 0; }
  tr.plain { cursor: default; }
  .warnote { border-left: 3px solid var(--warn); padding-left: 8px; }
  td.warn { color: var(--warn); font-weight: 600; }
  .link { border: 0; background: none; color: var(--muted); text-decoration: underline; padding: 0; margin-top: 6px; }
  .mbar { display: inline-flex; width: 120px; height: 8px; vertical-align: middle; margin-right: 8px; border-radius: 2px; overflow: hidden; background: var(--code); }
  .mbar i { display: block; height: 100%; }
  tr.detail td { white-space: normal; padding: 8px 0 14px 16px; cursor: default; }
  tr.detail:hover td { background: none; }
  tr.detail :global(pre) { max-height: 240px; overflow: auto; background: var(--code); border: 1px solid var(--line); border-radius: 6px; padding: 8px; font-size: 11.5px; white-space: pre-wrap; }
  .incidents { list-style: none; padding: 0; margin: 0; }
  .incidents li { padding: 3px 0 3px 10px; border-left: 3px solid var(--line-strong); margin-bottom: 4px; }
  .incidents li.open { border-left-color: var(--bad); }
  .explain { background: var(--code); border: 1px solid var(--line); border-radius: 8px; padding: 12px; font-size: 12px; overflow: auto; white-space: pre; }
  #charts { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 24px; }
  .ci-body { max-width: 760px; }
  @media (max-width: 640px) {
    #list { padding: 12px 12px 60px; }
    .opt { display: none; }
    #charts { grid-template-columns: 1fr; }
    .mbar { width: 50px; }
  }
</style>
