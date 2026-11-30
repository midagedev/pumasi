<script lang="ts">
  // Lines: each recent workflow run as a production line (GET api/lines).
  import { data } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock, real, dur, secs } from "../lib/format.ts";
  import { lineLayout, offPumasi, DONE, FOLDED, OPEN } from "../lib/lineLayout.ts";
  import type { Line, Station, StationJob } from "../lib/types.ts";
  import type { Key } from "../i18n/en.ts";
  import Section from "./Section.svelte";

  const view = $derived(data.lines);
  const served = $derived((data.state?.api || []).includes("lines"));
  let opened = $state<Record<string, boolean>>({});
  const idOf = (l: Line) => `${l.repo}#${l.runId}`;
  const flip = (l: Line) => (opened[idOf(l)] = !opened[idOf(l)]);

  const stWord = (s: string) => t(("st." + s) as Key);
  const counts = (l: Line) => {
    const d = l.stations.filter((s) => DONE.has(s.status)).length;
    const r = l.stations.filter((s) => s.status === "running").length;
    return [t("line.done", { d, n: l.stations.length }), r ? t("line.running", { n: r }) : "", l.waiting ? t("line.waiting", { n: l.waiting }) : ""].filter(Boolean).join(" · ");
  };
  const tone = (l: Line) => "t-" + (l.status === "completed" ? (l.conclusion === "success" ? "ok" : l.conclusion === "cancelled" ? "off" : "bad") : l.status === "in_progress" ? "run" : "wait");
  const jobWord = (j: StationJob) => (j.status === "completed" ? (j.conclusion === "success" ? t("st.success") : j.conclusion === "failure" ? t("st.failure") : j.conclusion === "cancelled" ? t("st.cancelled") : j.conclusion === "skipped" ? t("st.skipped") : j.conclusion || "") : j.status === "in_progress" ? t("st.running") : t("st.waiting"));
  const runnerWord = (j: StationJob) => (!j.runner ? "–" : j.pumasi ? `${j.runner} (${t("line.pumasiOn", { h: j.host || "" })})` : `${j.runner} (${t("line.notPumasi")})`);
  const sub = (s: Station) => {
    if (s.jobs.length > 1) return t("line.doneOf", { d: s.jobs.filter((j) => j.status === "completed").length, n: s.jobs.length });
    const j = s.jobs[0];
    return stWord(s.status) + (j?.runner ? " · " + (j.pumasi ? j.host || "pumasi" : t("line.notPumasi")) : "");
  };
  const title = (s: Station) => [`${s.name}: ${stWord(s.status)}`, ...s.jobs.map((j) => `${j.name} · ${jobWord(j)} · ${runnerWord(j)}` + (real(j.queued) && real(j.started) ? ` · ${t("job.waited")} ${dur(secs(j.queued!, j.started!))}` : "") + (real(j.started) && real(j.completed) ? ` · ${t("job.ran")} ${dur(secs(j.started!, j.completed!))}` : ""))].join("\n");
  const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + "…" : s);
  const curve = (e: { x1: number; y1: number; x2: number; y2: number }) => { const m = (e.x1 + e.x2) / 2; return `M${e.x1},${e.y1} C${m},${e.y1} ${m},${e.y2} ${e.x2},${e.y2}`; };
</script>

<Section id="lines" title={t("sec.lines")} explain={t("sec.lines.ex")}>
  {#if !served}
    <p class="none">{t("sec.lines.off")}</p>
  {:else if !view}
    <p class="none">{t("app.connecting")}</p>
  {:else if !view.lines.length}
    <p class="none">{view.note || t("sec.lines.none")}</p>
  {:else}
    <div class="runs">
      {#each view.lines as l, li (idOf(l))}
        {@const open = !!opened[idOf(l)]}
        {@const g = open ? OPEN : FOLDED}
        {@const L = lineLayout(l, g)}
        <article class="run" class:open>
          <div class="head">
            <button type="button" class="toggle" aria-expanded={open} onclick={() => flip(l)}>
              <span class="dot {tone(l)}"></span><b>{l.workflow || "workflow"}</b>
              {#if l.branch}<span class="muted">{l.branch}</span>{/if}
              <span class="muted">{counts(l)}</span>
              <span class="edges {l.edges}">{t(("line.edges." + l.edges) as Key)}</span>
              {#if l.error}<span class="bad">{t("line.github")}</span>{/if}
            </button>
            {#if l.url}<a class="runlink" href={l.url} target="_blank" rel="noopener">{t("line.run", { id: l.runId })}{(l.attempt || 1) > 1 ? " · " + t("line.attempt", { n: l.attempt! }) : ""}</a>{/if}
          </div>
          <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
          <div class="wrap hscroll" onclick={() => !open && flip(l)}>
            <svg class="line" class:open width={L.width + 4} height={L.height + 4} viewBox="-2 -2 {L.width + 4} {L.height + 4}" role="img" aria-label="{l.workflow}: {counts(l)}">
              <defs><pattern id="hatch-{li}" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><line x1="0" y1="0" x2="0" y2="6" class="hl" /></pattern></defs>
              {#each L.edges as e (e.from + ">" + e.to)}<path class="edge" d={curve(e)} />{/each}
              {#if L.entrance}
                <g class="entrance"><title>{t("line.entrance", { n: l.waiting })}</title>
                  <rect x={L.entrance.x} y={L.entrance.y} width={L.entrance.w} height={L.entrance.h} rx="4" />
                  <text x={L.entrance.x + L.entrance.w / 2} y={g.h / 2 + 4} text-anchor="middle">{open ? t("line.waiting", { n: l.waiting }) : l.waiting}</text>
                </g>
              {/if}
              {#each [...L.boxes.values()] as b (b.s.id)}
                {@const off = DONE.has(b.s.status) && offPumasi(b.s)}
                {@const link = open && b.s.jobs.length === 1 ? b.s.jobs[0].url : undefined}
                <a href={link} target={link ? "_blank" : undefined} rel={link ? "noopener" : undefined}>
                  <g class="st st-{b.s.status}"><title>{title(b.s)}</title>
                    <rect class="box" x={b.x} y={b.y} width={b.w} height={b.h} rx="4" />
                    {#if off}<rect class="hatch" x={b.x} y={b.y} width={b.w} height={b.h} rx="4" fill="url(#hatch-{li})" />{/if}
                    <rect class="lamp" x={b.x} y={b.y} width="4" height={b.h} />
                    {#if open}
                      <text class="name" x={b.x + 12} y={b.y + 19}>{clip(b.s.name + (b.s.jobs.length > 1 ? ` ×${b.s.jobs.length}` : ""), 23)}</text>
                      <text class="sub" x={b.x + 12} y={b.y + 36}>{clip(sub(b.s), 27)}</text>
                    {:else}
                      <text class="name" x={b.x + 10} y={b.y + 15}>{clip(b.s.name + (b.s.jobs.length > 1 ? ` ×${b.s.jobs.length}` : ""), 17)}</text>
                    {/if}
                  </g>
                </a>
              {/each}
            </svg>
          </div>
          {#if open}
            {#if l.edgesNote || l.error}<p class="note">{l.edgesNote ? t("line.needsNote", { t: l.edgesNote }) : ""} {l.error || ""}</p>{/if}
            <div class="hscroll">
              <table>
                <thead><tr><th>{t("line.col.station")}</th><th>{t("line.col.job")}</th><th>{t("line.col.status")}</th><th>{t("line.col.runner")}</th><th>{t("line.col.queued")}</th><th>{t("line.col.started")}</th><th>{t("line.col.finished")}</th><th></th></tr></thead>
                <tbody>
                  {#each l.stations as s (s.id)}
                    {#each s.jobs.length ? s.jobs : [null] as j, k (k)}
                      <tr class:off={j && j.runner && !j.pumasi}>
                        <td>{k === 0 ? s.name : ""}</td>
                        <td>{j ? j.name : "–"}</td>
                        <td class:bad={j?.conclusion === "failure"} class:warn={j && j.status !== "completed"} class:muted={!j}>{j ? jobWord(j) : stWord(s.status)}</td>
                        <td>{j ? runnerWord(j) : "–"}</td>
                        <td class="muted">{j && real(j.queued) ? clock(j.queued!, i18n.lang, true) : "–"}</td>
                        <td class="muted">{j && real(j.started) ? clock(j.started!, i18n.lang, true) : "–"}</td>
                        <td class="muted">{j && real(j.completed) ? clock(j.completed!, i18n.lang, true) : "–"}</td>
                        <td>{#if j?.url}<a href={j.url} target="_blank" rel="noopener">{t("line.jobLink")}</a>{/if}</td>
                      </tr>
                    {/each}
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        </article>
      {/each}
    </div>
  {/if}
</Section>

<style>
  .none { margin: 0; color: var(--muted); }
  .runs { display: flex; flex-direction: column; gap: 10px; }
  .run { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 10px 14px 12px; }
  .run.open { border-color: var(--line-strong); }
  .head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
  .toggle { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; flex: 1 1 auto; min-width: 0; border: 0; background: none; padding: 0; text-align: left; }
  .dot { flex: none; width: 8px; height: 8px; border-radius: 50%; display: inline-block; align-self: center; background: var(--faint); }
  .t-ok { background: var(--ok); } .t-bad { background: var(--bad); } .t-run { background: var(--run); } .t-wait { background: var(--warn); }
  .edges { font-size: var(--fs-s); color: var(--muted); border: 1px solid var(--line-strong); border-radius: 999px; padding: 0 8px; }
  .edges.learned { color: var(--warn); border-color: var(--warn); }
  .edges.none { border-style: dashed; }
  .runlink { font-size: var(--fs-s); }
  .wrap { padding: 8px 0 2px; cursor: pointer; }
  .run.open .wrap { cursor: default; }
  svg.line { display: block; font: 11px system-ui, -apple-system, "Segoe UI", "Apple SD Gothic Neo", sans-serif; }
  svg.line.open { font-size: 12.5px; }
  .edge { fill: none; stroke: var(--line-strong); stroke-width: 1.5; }
  .box { fill: var(--bg); stroke: var(--line-strong); }
  .lamp { fill: var(--faint); }
  text { fill: var(--ink); }
  .sub { fill: var(--muted); font-size: 11.5px; }
  .hl { stroke: var(--muted); stroke-width: 2; opacity: 0.4; }
  .entrance rect { fill: none; stroke: var(--warn); stroke-dasharray: 3 3; }
  .entrance text { fill: var(--warn); font-weight: 650; }
  .st-success .lamp { fill: var(--ok); }
  .st-failure .lamp { fill: var(--bad); } .st-failure .box { stroke: var(--bad); }
  .st-cancelled text { fill: var(--muted); }
  .st-skipped, .st-notrun { opacity: 0.5; }
  .st-waiting .box { stroke: var(--warn); stroke-dasharray: 4 3; } .st-waiting .lamp { fill: var(--warn); }
  .st-pending .box, .st-notrun .box { fill: none; stroke-dasharray: 2 3; } .st-pending text { fill: var(--muted); } .st-pending .lamp, .st-notrun .lamp { fill: none; }
  .st-running .box { stroke: var(--run); stroke-width: 1.5; animation: pulse 1.8s ease-in-out infinite; } .st-running .lamp { fill: var(--run); }
  @keyframes pulse { 50% { stroke-opacity: 0.35; } }
  @media (prefers-reduced-motion: reduce) { .st-running .box { animation: none; } }
  a:hover .box { stroke: var(--link); }
  .note { color: var(--muted); font-size: var(--fs-s); margin: 8px 0 0; }
  table { margin-top: 8px; font-size: var(--fs-s); }
  tr.off td:first-child { box-shadow: inset 3px 0 var(--other); padding-left: 8px; }
</style>
