<script lang="ts">
  // The alarm board: open problems, warnings, and the problem findings no incident speaks for.
  import { data } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t, kindName } from "../lib/i18n.svelte.ts";
  import { subjectOf, type Sel } from "../lib/derive.ts";
  import { ago, since, moreProblems, problemLabel } from "../legacy/util.js";
  const s = $derived(data.state!);
  type It = { cls: string; kind: string; label: string; text: string; age?: string; sel?: Sel | null };
  const items = $derived<It[]>([
    ...s.incidents.map((i) => ({ cls: "problem", kind: i.kind, label: kindName(i.kind), text: i.detail, age: t("alarm.for", { d: ago(since(i.openedAt)) }), sel: subjectOf(i, s, data.jobs) })),
    ...(s.warnings || []).map((w) => ({ cls: "warning", kind: "warning", label: t("alarm.warning"), text: w })),
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    ...moreProblems(s.incidents, data.findings).map((f: any) => ({ cls: "problem", kind: f.kind, label: problemLabel(f), text: f.text, sel: f.runner ? { kind: "runner", id: f.runner } as Sel : f.host ? { kind: "host", id: f.host } as Sel : null })),
  ]);
  const bad = $derived(items.filter((i) => i.cls === "problem").length);
</script>

{#if items.length}
  <aside id="alarms" class="panelish" class:warn-only={!bad} aria-label={t("alarm.label")}>
    <h2><span class="lamp"></span><span id="alarm-title">{t("alarm.title", { n: items.length })}</span></h2>
    <ul id="alarm-list">
      {#each items as it, i (i)}
        <li class={it.cls} data-kind={it.kind}><button type="button" onclick={() => it.sel && select(it.sel)}>
          <span class="k">{it.label}</span>{#if it.age}<span class="age">{it.age}</span>{/if}<div>{it.text}</div>
        </button></li>
      {/each}
    </ul>
  </aside>
{/if}
