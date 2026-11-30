<script lang="ts">
  // The details of what is selected, beside every view: a host, a class, a
  // runner, a waiting or finished job, the priority line, the mode, explain.
  // A poll updates it in place: what is being typed or read stays.
  import { data } from "../lib/data.svelte.ts";
  import { ui, select } from "../lib/ui.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { jobKey } from "../lib/derive.ts";
  import { classesOf } from "../legacy/world.js";
  import HostPanel from "./HostPanel.svelte";
  import ClassPanel from "./ClassPanel.svelte";
  import RunnerPanel from "./RunnerPanel.svelte";
  import JobPanel from "./JobPanel.svelte";
  import DonePanel from "./DonePanel.svelte";
  import ExplainPanel from "./ExplainPanel.svelte";
  import PriorityPanel from "./PriorityPanel.svelte";
  import ModePanel from "./ModePanel.svelte";

  const s = $derived(data.state);
  const sel = $derived(ui.sel);
  // a selection whose subject is gone (a job that started, a runner that ended) closes
  const there = $derived.by(() => {
    if (!sel || !s) return false;
    const id = sel.id;
    switch (sel.kind) {
      case "host": return s.hosts.some((h) => h.name === id);
      case "runner": return s.runners.some((r) => r.name === id);
      case "done": return data.jobs.some((j) => "s:" + j.runner === id);
      case "job": return (s.waitingJobs || []).some((j) => jobKey(j) === id);
      case "class": return classesOf(s).some((c: { name: string }) => c.name === id);
      default: return true;
    }
  });
  const key = $derived(sel ? sel.kind + ":" + (sel.id || "") : "");
</script>

{#if sel && s && there}
  <aside id="panel" class="panelish" aria-label={t("p.details")}>
    <button id="panel-close" type="button" aria-label={t("p.close")} onclick={() => select(null)}>×</button>
    <div id="panel-body" aria-live="polite">
      {#key key}
        {#if sel.kind === "host"}<HostPanel id={sel.id!} />
        {:else if sel.kind === "class"}<ClassPanel id={sel.id!} />
        {:else if sel.kind === "runner"}<RunnerPanel id={sel.id!} />
        {:else if sel.kind === "job"}<JobPanel id={sel.id!} expedite={!!sel.expedite} />
        {:else if sel.kind === "done"}<DonePanel id={sel.id!} />
        {:else if sel.kind === "explain"}<ExplainPanel />
        {:else if sel.kind === "priority"}<PriorityPanel />
        {:else if sel.kind === "mode"}<ModePanel />{/if}
      {/key}
    </div>
  </aside>
{/if}
