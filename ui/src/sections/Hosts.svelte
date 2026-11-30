<script lang="ts">
  // Hosts: one stacked bar per machine for memory and one for cores: runners by
  // class, the machine's other use, its reserve, what is free.
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { gb, cores, dur } from "../lib/format.ts";
  import { hostState, memParts, cpuParts, type Part } from "../lib/hosts.ts";
  import { colorOf } from "../lib/colors.ts";
  import Section from "./Section.svelte";
  let { colors }: { colors: Record<string, string> } = $props();

  const s = $derived(data.state!);
  const fill = (p: Part) => (p.key === "class" ? colorOf(colors, p.cls!) : `var(--${p.key === "other" ? "other" : p.key === "reserve" ? "reserve" : "free"})`);
  const label = (p: Part, f: (v: number) => string) => `${p.key === "class" ? p.cls : t(("host." + p.key) as "host.free")}: ${f(p.v)}`;
  const stateWord = (h: (typeof s.hosts)[number]) => {
    const st = hostState(h);
    return st === "closed" ? t("host.closed", { why: h.closed! }) : t(("host." + st) as "host.ok");
  };
  const press = (h: (typeof s.hosts)[number]) => {
    const L = s.limits;
    const ps = [["cpu", h.cpuPressure, L?.psiCpu], ["mem", h.memPressure, L?.psiMemory], ["io", h.ioPressure, L?.psiIo]].filter(([, v]) => (v as number) >= 1) as [string, number, number | undefined][];
    return ps.map(([k, v, lim]) => ({ text: `${k} ${v.toFixed(0)}%`, over: lim !== undefined && lim > 0 && v >= lim }));
  };
  // the controller's own line (diskMinFree): under it the host is closed; under twice it, nearly
  const diskTone = (p: number) => { const m = s.limits?.diskMinFree || 0; return m > 0 && p < m ? "bad" : m > 0 && p < 2 * m ? "warn" : "muted"; };
</script>

<Section id="hosts" title={t("sec.hosts")} explain={t("sec.hosts.ex")}>
  <div class="keys">
    <span><i style="background:var(--other)"></i>{t("host.other")}</span>
    <span><i style="background:var(--reserve)"></i>{t("host.reserve")}</span>
    <span><i style="background:var(--free)"></i>{t("host.free")}</span>
  </div>
  <div class="hosts">
    {#each s.hosts as h (h.name)}
      {@const st = hostState(h)}
      {@const M = memParts(h, s.runners)}
      {@const C = cpuParts(h, s.runners)}
      {@const free = M.parts.find((p) => p.key === "free")!.v}
      {@const cfree = C.parts.find((p) => p.key === "free")!.v}
      <div class="host">
        <div class="hd">
          <button type="button" class="pick" data-host={h.name} onclick={() => select({ kind: "host", id: h.name })}><b>{h.name}</b></button>
          <span class="st st-{st}">{stateWord(h)}</span>
          <span class="muted">{t("host.runners", { n: h.runners })} · {h.kind} · {h.os}</span>
          {#if press(h).length}<span class="muted">{t("host.pressure")}{#each press(h) as p, i (p.text)}{(i ? " · " : " ")}<span class:warn={p.over}>{p.text}</span>{/each}</span>{/if}
          {#if h.diskFreePct !== undefined && h.diskFreePct !== null}<span class={diskTone(h.diskFreePct)}>{t("host.disk", { p: h.diskFreePct.toFixed(0) })}</span>{/if}
          {#if !h.reachable && h.seenSeconds}<span class="bad">{dur(h.seenSeconds)}</span>{/if}
        </div>
        <div class="row">
          <span class="k">{t("host.mem")}</span>
          <div class="bar" title="{gb(M.total)}">{#each M.parts as p, i (i)}{#if p.v > 0}<i style="flex:{p.v};background:{fill(p)}" title={label(p, gb)}></i>{/if}{/each}</div>
          <span class="v">{gb(free)} {t("host.free")} <span class="muted">{t("host.of", { v: gb(M.total) })}</span></span>
        </div>
        <div class="row">
          <span class="k">{t("host.cpu")}</span>
          <div class="bar">{#each C.parts as p, i (i)}{#if p.v > 0}<i style="flex:{p.v};background:{fill(p)}" title={label(p, cores)}></i>{/if}{/each}</div>
          <span class="v">{cores(cfree)} {t("host.free")} <span class="muted">{t("host.of", { v: cores(C.total) })}{(h.cpuShare || 1) > 1 ? " · " + t("host.shared", { x: h.cpuShare! }) : ""}</span></span>
        </div>
      </div>
    {/each}
  </div>
</Section>

<style>
  .keys { display: flex; gap: 14px; font-size: var(--fs-s); color: var(--muted); margin-bottom: 8px; }
  .keys i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: -1px; }
  .hosts { display: flex; flex-direction: column; gap: 10px; }
  .host { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 12px 16px; }
  .hd { display: flex; gap: 12px; align-items: baseline; flex-wrap: wrap; margin-bottom: 8px; font-size: var(--fs-s); }
  .hd b { font-size: var(--fs); }
  .st { font-weight: 600; }
  .st-ok { color: var(--ok); } .st-unreachable { color: var(--bad); } .st-closed { color: var(--warn); } .st-full { color: var(--warn); }
  .row { display: grid; grid-template-columns: 56px 1fr 210px; gap: 12px; align-items: center; margin-top: 4px; }
  .k { font-size: var(--fs-s); color: var(--muted); }
  .bar { display: flex; height: 14px; border-radius: 3px; overflow: hidden; background: var(--track); gap: 1px; }
  .bar i { min-width: 1px; }
  .v { font-size: var(--fs-s); white-space: nowrap; }
  @media (max-width: 640px) { .row { grid-template-columns: 1fr; gap: 2px; } .k { display: none; } .row { margin-top: 8px; } }
</style>
