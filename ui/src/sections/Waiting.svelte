<script lang="ts">
  // Waiting: per class, a dot per job and a bar for the longest wait, the reason under it.
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { dur, clock } from "../lib/format.ts";
  import { untakenGroups } from "../lib/derive.ts";
  import { colorOf } from "../lib/colors.ts";
  import type { WaitingJob } from "../lib/types.ts";
  import Section from "./Section.svelte";
  let { colors }: { colors: Record<string, string> } = $props();

  const groups = $derived.by(() => {
    const jobs = (data.state!.waitingJobs || []).slice().sort((a, b) => (a.position || 1e9) - (b.position || 1e9));
    const m = new Map<string, WaitingJob[]>();
    for (const j of jobs) m.set(j.class, [...(m.get(j.class) || []), j]);
    const reason = new Map((data.state!.waiting || []).map((w) => [w.class, w.reason || ""]));
    return [...m.entries()].map(([cls, js]) => ({ cls, js, longest: Math.max(...js.map((j) => j.waitedSeconds || 0)), reason: reason.get(cls) || js[0].reason || "", next: js.find((j) => j.expect) }));
  });
  // the jobs GitHub holds for overflow classes' labels that no runner took: on the same scale
  const gh = $derived(untakenGroups(data.state!));
  const ghAt = $derived(data.state!.untakenAt);
  const ghNote = $derived(data.state!.untakenNote || "");
  const scale = $derived(Math.max(60, ...groups.map((g) => g.longest), ...gh.map((g) => g.longest)));
  const alert = $derived(data.state?.limits?.waitAlertSeconds || 600);
</script>

<Section id="waiting" title={t("sec.waiting")} explain={t("sec.waiting.ex")} count={(data.state!.waitingJobs || []).length || ""}>
  {#if groups.length}
    <div class="list">
      {#each groups as g (g.cls)}
        <div class="grp">
          <button type="button" class="cls pick" data-class={g.cls} onclick={() => select({ kind: "class", id: g.cls })}><span class="sw" style="background:{colorOf(colors, g.cls)}"></span>{g.cls}</button>
          <div class="dots">{#each g.js as j (j.id)}<i style="background:{colorOf(colors, g.cls)}" class:exp={j.expedited} title="{j.job} · {dur(j.waitedSeconds)}"></i>{/each}</div>
          <div class="bar"><i style="width:{(g.longest / scale) * 100}%" class:long={g.longest >= alert}></i></div>
          <div class="d" class:warn={g.longest >= alert}>{dur(g.longest)}</div>
          <div class="why">
            <span class="muted">{g.js[0].job}{g.js.length > 1 ? " · " + t("wait.more", { n: g.js.length - 1 }) : ""}{g.reason ? " — " : ""}</span>{g.reason || ""}
            {#if g.next?.expect}{@const e = g.next.expect}{@const soon = e.inSeconds < 5}<div class="eta">{e.after ? t(soon ? "wait.soonAfter" : "wait.nextAfter", { d: dur(e.inSeconds), h: e.host || "", a: e.after }) : t(soon ? "wait.soon" : "wait.next", { d: dur(e.inSeconds), h: e.host || "" })}</div>{/if}
          </div>
        </div>
      {/each}
    </div>
  {:else}
    <p class="none">{gh.length ? t("sec.waiting.noneHere") : t("sec.waiting.none")}</p>
  {/if}
  {#if gh.length || ghNote}
    <div class="gh" id="untaken">
      <h3>{t("unt.title")}{#if gh.length}<span class="n">{gh.reduce((a, g) => a + g.js.length, 0)}</span>{/if}{#if ghAt}<span class="muted at">{t("unt.asOf", { t: clock(ghAt, i18n.lang) })}</span>{/if}</h3>
      <p class="muted ex">{t("unt.ex")}</p>
      {#if ghNote}<p class="note">{ghNote}</p>{/if}
      {#if gh.length}
        <div class="list">
          {#each gh as g (g.cls)}
            <div class="grp" data-untaken-class={g.cls}>
              <button type="button" class="cls pick" data-class={g.cls} onclick={() => select({ kind: "class", id: g.cls })}><span class="sw" style="background:{colorOf(colors, g.cls)}"></span>{g.cls}<span class="muted cnt">{g.js.length}</span></button>
              <div class="dots">{#each g.js as j, i (i)}<i style="background:{colorOf(colors, g.cls)}" title="{j.job} · {dur(j.waitedSeconds)}"></i>{/each}</div>
              <div class="bar"><i style="width:{(g.longest / scale) * 100}%" class:long={g.longest >= alert}></i></div>
              <div class="d" class:warn={g.longest >= alert}>{dur(g.longest)}</div>
              <div class="why muted">{g.js[0].job || ""}{g.js.length > 1 ? " · " + t("wait.more", { n: g.js.length - 1 }) : ""}{" — " + t("unt.may", { c: g.classes.join(", ") })}</div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</Section>

<style>
  .list { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 6px 16px; }
  .grp { display: grid; grid-template-columns: minmax(80px, 140px) minmax(40px, 120px) 1fr 64px; gap: 4px 14px; align-items: center; padding: 10px 0; border-bottom: 1px solid var(--line); }
  .grp:last-child { border-bottom: 0; }
  .cls { font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .sw { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 6px; }
  .dots { display: flex; flex-wrap: wrap; gap: 3px; }
  .dots i { width: 9px; height: 9px; border-radius: 50%; }
  .dots i.exp { outline: 2px solid var(--bad); outline-offset: 1px; }
  .bar { height: 8px; background: var(--track); border-radius: 4px; overflow: hidden; }
  .bar i { display: block; height: 100%; background: var(--faint); border-radius: 4px; }
  .bar i.long { background: var(--warn); }
  .d { text-align: right; font-size: var(--fs-s); }
  .why { grid-column: 1 / -1; font-size: var(--fs-s); }
  .eta { color: var(--ok); }
  .none { margin: 0; color: var(--muted); }
  .gh { margin-top: 18px; }
  .gh h3 { font-size: var(--fs-m); font-weight: 600; margin: 0 0 2px; display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
  .gh h3 .n { color: var(--warn); }
  .gh h3 .at { font-size: var(--fs-s); font-weight: 400; }
  .gh .ex { font-size: var(--fs-s); margin: 0 0 8px; }
  .gh .note { font-size: var(--fs-s); margin: 0 0 8px; border-left: 3px solid var(--warn); padding-left: 8px; }
  .cnt { margin-left: 6px; font-weight: 400; }
  @media (max-width: 640px) { .grp { grid-template-columns: 1fr auto; } .dots { grid-column: 1 / -1; } .bar { grid-column: 1; } }
</style>
