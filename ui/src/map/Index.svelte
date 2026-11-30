<script lang="ts">
  // The left column over the map: each host and how full it is, the waiting
  // jobs in the order they get room (with Run next), and the classes.
  import { data, has } from "../lib/data.svelte.ts";
  import { ui, select, setView } from "../lib/ui.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { jobKey, waitRows, waitCounts, whyText, short } from "../lib/derive.ts";
  import { hostLoad, cpus, gb, cardGB, GiB, readyLine, ago, expectText, rgb } from "../legacy/util.js";
  import { classesOf } from "../legacy/world.js";
  import { ordinal, hostWord } from "../panel/parts.ts";
  import Lvl from "../components/Lvl.svelte";
  /* eslint-disable @typescript-eslint/no-explicit-any */
  let { onruns }: { onruns: () => void } = $props();
  const s = $derived(data.state!);
  const sel = $derived(ui.sel);
  const cur = (kind: string, id: string) => (sel && sel.kind === kind && sel.id === id ? "true" : "false");
  let collapsed = $state(innerWidth < 640);
  const wc = $derived(waitCounts(s));
  const rows = $derived(waitRows(s));
  const going = $derived(rows.filter((j) => j._go));
  const held = $derived(rows.filter((j) => !j._go));
  const show = $derived(held.slice(0, 7));
  const alert = $derived(s.limits?.waitAlertSeconds || 600);
  const hosts = $derived(s.hosts.map((h) => ({ h, L: hostLoad(h, s.runners) as any })));
  const offJobs = (h: any, L: any) => t("idx.stillRunning", { n: s.runners.filter((r) => r.host === h.name && r.job).length }) + (L.ready ? " · " + t("chip.ready", { n: L.ready }) : "");
  const why = (j: any) => { const w = whyText(j); return w.go ? t("idx.go") : w.behind !== undefined ? t("jp.behind", { j: w.behind || t("jp.older"), c: w.cls || "" }) : w.text || ""; };
  const classes = $derived(classesOf(s) as any[]);
</script>

<nav id="index" class="panelish" aria-label={t("idx.label")} data-collapsed={collapsed}>
  <button id="index-toggle" type="button" aria-expanded={!collapsed} aria-controls="index-body" onclick={() => (collapsed = !collapsed)}>{t("idx.toggle", { n: wc.waiting })}</button>
  <div id="index-body">
    <h2>{t("idx.hosts")} <small>{t("idx.howFull")}</small></h2>
    <ul id="index-hosts">
      {#each hosts as { h, L } (h.name)}
        {@const off = L.word === "offline" || L.word === "no data"}
        {@const ready = readyLine(L)}
        <li><button type="button" data-host={h.name} data-state={L.word} aria-current={cur("host", h.name)} onclick={() => select({ kind: "host", id: h.name })}
          aria-label="{h.name}: {hostWord(L.word)}{L.why ? ' (' + L.why + ')' : ''}, {L.cpu ? cpus(L.cpu.free) : '-'} · {L.mem ? gb(L.mem.free) : '-'}">
          <span class="dot {L.tone}"></span><span class="name">{h.name}</span><span class="word {L.tone}">{off ? hostWord(L.word) : hostWord(L.word) + (L.why ? ": " + L.why : "")}</span>
          {#if off}<span class="sub">{(L.why ? L.why + " · " : "") + offJobs(h, L)}</span>
          {:else}
            <span class="gauges">
              {#each [["CPU", L.cpu, L.cpu ? short(L.cpu.free) : ""], [t("idx.mem"), L.mem, L.mem ? cardGB(L.mem.free / GiB) + "G" : ""]] as [label, p, free] (label)}
                <span class="g"><span class="gl">{label}</span>
                  <span class="gbar">{#if p}<i class="mine {L.tone === 'ready' ? 'warn' : L.tone}" style="width:{((p.seg.held + p.seg.kept) * 100).toFixed(1)}%"></i><i class="give" style="width:{(p.seg.give * 100).toFixed(1)}%"></i><i class="other" style="width:{(p.seg.other * 100).toFixed(1)}%"></i><b class="used" style="width:{(p.seg.used * 100).toFixed(1)}%"></b>{/if}</span>
                  <span class="gp" class:short={p && p.free <= 0.05 * p.lend && p.room <= 0.05 * p.lend} class:ready={p && p.free <= 0.05 * p.lend && p.room > 0.05 * p.lend}>{p ? t("idx.free", { v: free }) : "-"}</span></span>
              {/each}
            </span>
            {#if ready}<span class="sub ready">{ready}</span>{/if}
            {#if L.share > 1}<span class="sub">{t("idx.shared", { x: L.share, n: h.cpus, v: short(L.cpu ? L.cpu.lend : 0) })}</span>{/if}
          {/if}
        </button></li>
      {/each}
    </ul>
    <h2 id="waiting-title">{t("idx.waiting")} <b>{wc.waiting}</b>{#if wc.starting}<small>{t("idx.plusStarting", { n: wc.starting })}</small>{/if}<small class="hint">{t("idx.firstFirst")}</small></h2>
    <ol id="index-waiting">
      {#if going.length}<li class="go starting"><span><b>{t("idx.startingNow")}</b> {going.map((j) => j.job || t("idx.aJob")).join(", ")}</span></li>{/if}
      {#each show as j, i (jobKey(j))}
        <li class:hot={(j.waitedSeconds || 0) > alert}>
          <button type="button" class="wj" data-job-id={j.githubJobId || undefined} data-run-id={j.runId || undefined} data-class={j.class} aria-current={cur("job", jobKey(j))} onclick={() => select({ kind: "job", id: jobKey(j) })}>
            <span class="pos" title={j.position ? t("idx.wholeLine", { o: ordinal(j.position, i18n.lang) }) : undefined}>{i + 1}</span>
            <span class="jn"><Lvl level={j.level} expedited={!!j.expedited} /> {j.job || t("jp.unnamed")}</span>
            <span class="age">{ago(j.waitedSeconds)}</span>
            <span class="why">{why(j)}</span>
            {#if j.expect}<span class="eta">{expectText(j.expect, s.runners, j.job, s.waitingJobs || [])}</span>{/if}
          </button>
          {#if !j.expedited && i > 0}<button type="button" class="runnext" data-action="run-next" title={t("idx.runNextTitle")} aria-label={t("idx.runNextLabel", { j: j.job || "" })} onclick={() => select({ kind: "job", id: jobKey(j), expedite: true })}>{t("idx.runNext")}</button>{/if}
        </li>
      {/each}
      {#if held.length > show.length}<li class="more"><button type="button" onclick={() => select({ kind: "priority" })}>{t("idx.more", { n: held.length - show.length })}</button></li>{/if}
      {#if !held.length}<li class="none">{t("idx.none")}</li>{/if}
    </ol>
    <h2>{t("idx.classes")} <small>{t("idx.aBelt")}</small></h2>
    <ul id="index-lines">
      {#each classes as c (c.name)}
        {@const w = (s.waiting || []).find((x) => x.class === c.name)}
        <li><button type="button" data-class={c.name} aria-current={cur("class", c.name)} title={w ? t("idx.classTitle", { n: w.jobs, o: ordinal(w.order, i18n.lang), d: ago(w.oldestSeconds) }) : t("idx.nothingWaiting")} onclick={() => select({ kind: "class", id: c.name })}>
          <span class="swatch" style="background:{rgb(c.color)}"></span><span class="name">{c.name}</span>
          <span class="n" class:hot={w && (w.oldestSeconds || 0) > alert} class:warn={w && !((w.oldestSeconds || 0) > alert)}>{w ? w.jobs : "0"}</span>
        </button></li>
      {/each}
    </ul>
    {#if has("lines")}<button id="index-runs" type="button" onclick={() => { setView("list"); onruns(); }}>{t("idx.runs")}</button>{/if}
  </div>
</nav>
