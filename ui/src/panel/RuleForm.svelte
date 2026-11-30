<script lang="ts">
  // Add a priority rule: POST api/priority/rules. What is chosen here is the
  // component's own state, so a poll redrawing the panel leaves it as it is.
  import { data, refresh } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { write } from "../lib/write.svelte.ts";
  import { classesOf } from "../legacy/world.js";
  import Copyable from "../components/Copyable.svelte";
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const classes = $derived(classesOf(data.state).map((c: any) => c.name as string));
  const empty = () => ({ class: "", workflow: "", job: "", branch: "", event: "", level: "high", for: "2h" });
  let f = $state(empty());
  let answer = $state<{ kind: "note" | "err" | "yaml"; text: string } | null>(null);
  async function submit(ev: SubmitEvent) {
    ev.preventDefault();
    const match: Record<string, string> = {};
    for (const k of ["class", "workflow", "job", "branch", "event"] as const) if (f[k]) match[k] = f[k];
    if (!Object.keys(match).length) { answer = { kind: "err", text: t("rf.needOne") }; return; }
    const body: Record<string, unknown> = { match, level: f.level };
    if (f.for) body.for = f.for;
    const r = await write("POST", "priority/rules", body);
    if (r.ok) { f = empty(); answer = { kind: "note", text: t("rf.added") }; refresh(); }
    else if (r.missing) {
      const yaml = "priority:\n  - {match: {" + Object.entries(match).map(([k, v]) => `${k}: ${/[*?[]/.test(v) ? JSON.stringify(v) : v}`).join(", ") + "}, level: " + f.level + "}";
      answer = { kind: "yaml", text: yaml };
    } else answer = { kind: "err", text: r.error || "" };
  }
</script>

<form class="rule" aria-label={t("rf.label")} onsubmit={submit}>
  <label for="rf-class">{t("rf.class")}</label>
  <select id="rf-class" name="class" bind:value={f.class}><option value="">{t("rf.any")}</option>{#each classes as c (c)}<option value={c}>{c}</option>{/each}</select>
  <label for="rf-wf">{t("rf.workflow")}</label>
  <input id="rf-wf" name="workflow" placeholder="deploy-*.yml" bind:value={f.workflow} />
  <label for="rf-job">{t("rf.job")}</label>
  <input id="rf-job" name="job" placeholder="glob" bind:value={f.job} />
  <label for="rf-br">{t("rf.branch")}</label>
  <input id="rf-br" name="branch" placeholder="release/*" bind:value={f.branch} />
  <label for="rf-ev">{t("rf.event")}</label>
  <select id="rf-ev" name="event" bind:value={f.event}>{#each ["", "push", "pull_request", "schedule", "workflow_dispatch", "merge_group"] as e (e)}<option value={e}>{e || t("rf.any")}</option>{/each}</select>
  <label for="rf-lv">{t("rf.level")}</label>
  <select id="rf-lv" name="level" bind:value={f.level}>{#each ["high", "normal", "low"] as e (e)}<option value={e}>{t(("lvl." + e) as "lvl.high")}</option>{/each}</select>
  <label for="rf-for">{t("rf.for")}</label>
  <select id="rf-for" name="for" bind:value={f.for}>{#each ["2h", "30m", "1h", "4h", "8h", ""] as e (e)}<option value={e}>{e || t("rf.untilRemoved")}</option>{/each}</select>
  <div class="act full"><button type="submit" class="primary" data-action="rule-add">{t("rf.add")}</button></div>
</form>
{#if answer}
  {#if answer.kind === "yaml"}<div class="note">{t("rf.noApi")}</div><Copyable cmd={answer.text} where="pumasi.yaml" why={t("rf.firstWins")} />
  {:else}<div class={answer.kind} data-answer>{answer.text}</div>{/if}
{/if}
