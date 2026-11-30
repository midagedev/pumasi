<script lang="ts">
  // The four cards: hosts, runners, waiting jobs, recent jobs.
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { dur } from "../lib/format.ts";
  import { hostState } from "../lib/hosts.ts";
  import { resWord } from "../panel/parts.ts";
  import { colorOf } from "../lib/colors.ts";
  let { colors }: { colors: Record<string, string> } = $props();

  const s = $derived(data.state!);
  const reach = $derived(s.hosts.filter((h) => h.reachable).length);
  const busy = $derived(s.runners.filter((r) => r.job).length);
  const byClass = $derived.by(() => {
    const m = new Map<string, number>();
    for (const r of s.runners) m.set(r.class, (m.get(r.class) || 0) + 1);
    return [...m.entries()];
  });
  const waiting = $derived(s.waitingJobs || []);
  const oldest = $derived(Math.max(0, ...waiting.map((j) => j.waitedSeconds || 0)));
  // jobs GitHub holds for an overflow class's labels that no runner took (a newer controller says)
  const untaken = $derived(s.untaken || []);
  const untakenOldest = $derived(Math.max(0, ...untaken.map((j) => j.waitedSeconds || 0)));
  const waitBy = $derived.by(() => {
    const m = new Map<string, number>();
    for (const j of waiting) m.set(j.class, (m.get(j.class) || 0) + 1);
    return [...m.entries()];
  });
  // oldest first, so the newest is on the right
  const done = $derived(data.jobs.filter((j) => j.result || j.finishedAt).slice().reverse());
  const ok = $derived(done.filter((j) => j.result === "succeeded").length);
  const bad = $derived(done.filter((j) => j.result === "failed" || (j.oomKills || 0) > 0).length);
  const tone = (r: string, oom?: number) => ((oom || 0) > 0 || r === "failed" ? "bad" : r === "succeeded" ? "ok" : "other");
</script>

<div class="cards">
  <div class="card" class:alert={reach < s.hosts.length}>
    <div class="k">{t("sum.hosts")}</div>
    <div class="v"><b>{reach}</b><span>{t("sum.reachable", { m: s.hosts.length })}</span></div>
    <div class="bar">{#each s.hosts as h (h.name)}<i class="h-{hostState(h)}" title="{h.name}: {hostState(h)}"></i>{/each}</div>
  </div>
  <div class="card">
    <div class="k">{t("sum.runners")}</div>
    <div class="v"><b>{s.runners.length}</b><span>{t("sum.running", { n: s.runners.length, j: busy })}</span></div>
    <div class="bar flex">{#each byClass as [c, n] (c)}<i style="flex:{n};background:{colorOf(colors, c)}" title="{c} {n}"></i>{/each}</div>
  </div>
  <div class="card" class:wait={waiting.length > 0 || untaken.length > 0}>
    <div class="k">{t("sum.waiting")}</div>
    {#if waiting.length}
      <div class="v"><b>{waiting.length}</b><span>{t("sum.oldest", { n: waiting.length, d: dur(oldest) })}</span></div>
    {:else}
      <div class="v"><b>0</b><span>{t("sum.noneWaiting")}</span></div>
    {/if}
    {#if untaken.length}<div class="sub gh" data-untaken={untaken.length}>{t("unt.card", { n: untaken.length, d: dur(untakenOldest) })}</div>{/if}
    {#if waiting.length}<div class="sub">{#each waitBy as [c, n], i (c)}{i ? " · " : ""}<span class="sw" style="background:{colorOf(colors, c)}"></span>{c} {n}{/each}</div>{/if}
  </div>
  <div class="card">
    <div class="k">{t("sum.recent")}<span class="muted">{" · " + t("sum.recentOf", { n: done.length })}</span></div>
    <div class="v"><b>{ok}</b><span>{t("sum.okFailed", { bad })}</span></div>
    <div class="ticks">{#each done as j, i (i)}<i class="t-{tone(j.result, j.oomKills)}" title="{j.job} · {j.result || j.oomKills ? resWord(j.result, j.oomKills) : j.state}"></i>{/each}</div>
  </div>
</div>

<style>
  .cards { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; }
  .card { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 14px 16px 16px; min-width: 0; border-top: 3px solid transparent; }
  .card.wait { border-top-color: var(--warn); }
  .card.alert { border-top-color: var(--bad); }
  .k { font-size: var(--fs-s); color: var(--muted); }
  .v { display: flex; align-items: baseline; gap: 6px; margin: 4px 0 10px; min-width: 0; }
  .v b { font-size: var(--fs-xl); font-weight: 650; line-height: 1.1; }
  .v span { color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .bar { display: flex; gap: 3px; height: 8px; }
  .bar i { flex: 1; border-radius: 2px; background: var(--ok); }
  .bar.flex { gap: 2px; }
  .h-unreachable { background: var(--bad) !important; }
  .h-closed { background: var(--warn) !important; }
  .h-full { background: var(--run) !important; }
  .sub { font-size: var(--fs-s); color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .sub.gh { color: var(--warn); font-weight: 600; margin: -6px 0 4px; }
  .sw { display: inline-block; width: 8px; height: 8px; border-radius: 2px; margin-right: 4px; vertical-align: 0; }
  .ticks { display: flex; gap: 2px; height: 14px; }
  .ticks i { flex: 1; max-width: 6px; border-radius: 1px; }
  .t-ok { background: var(--ok); }
  .t-bad { background: var(--bad); }
  .t-other { background: var(--other); }
  @media (max-width: 900px) { .cards { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
  @media (max-width: 520px) { .card { padding: 12px; } .v b { font-size: 26px; } .v span, .sub { white-space: normal; } }
</style>
