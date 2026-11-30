<script lang="ts">
  // Problems now: what explain calls a problem (the setup's warnings have their
  // own section), each with how long it has been open and the command to type.
  import { data } from "../lib/data.svelte.ts";
  import { t, kindName } from "../lib/i18n.svelte.ts";
  import { dur } from "../lib/format.ts";
  import Section from "./Section.svelte";
  import type { Finding } from "../lib/types.ts";

  interface Row { kind: string; text: string; since?: number; next: Finding["next"] }
  const rows = $derived.by((): Row[] => {
    const s = data.state!;
    const open = s.incidents || [];
    const since = (subject?: string, kind?: string) => {
      const i = open.find((x) => x.subject === subject && (x.kind === kind || kind === "host"));
      return i ? (Date.now() - new Date(i.openedAt).getTime()) / 1000 : undefined;
    };
    if (data.findings.length) {
      return data.findings.filter((f) => f.level === "problem" && f.kind !== "warning").map((f) => ({ kind: f.kind, text: f.text, since: since(f.subject, f.kind), next: f.next }));
    }
    return open.map((i) => ({ kind: i.kind, text: i.detail, since: (Date.now() - new Date(i.openedAt).getTime()) / 1000, next: i.action ? [{ run: i.action }] : [] }));
  });
  const notes = $derived(data.findings.filter((f) => f.level === "note"));
  let copied = $state("");
  const copy = async (v: string) => { try { await navigator.clipboard.writeText(v); copied = v; setTimeout(() => (copied = ""), 1500); } catch { /* no clipboard */ } };
</script>

<Section id="problems" title={t("sec.problems")} explain={t("sec.problems.ex")} count={rows.length || ""}>
  {#if rows.length}
    <ul class="rows">
      {#each rows as r, i (i)}
        <li>
          <div class="top"><span class="kind">{kindName(r.kind)}</span><span class="text">{r.text}</span>{#if r.since !== undefined}<span class="since">{t("since", { d: dur(r.since) })}</span>{/if}</div>
          {#if r.next?.length}
            <div class="next">{#each r.next as n, k (k)}{#if n.run}<span class="cmd"><code>{n.run}</code><button type="button" class="linkish" onclick={() => copy(n.run!)}>{copied === n.run ? t("copied") : t("copy")}</button>{#if n.why}<span class="muted">{" " + n.why}</span>{/if}</span>{/if}{/each}</div>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="none">{t("sec.problems.none")}</p>
  {/if}
  {#if notes.length}
    <details class="notes"><summary>{t("sec.notes")} · {notes.length}</summary><ul>{#each notes as n, i (i)}<li><span class="kind">{kindName(n.kind)}</span> {n.text}</li>{/each}</ul></details>
  {/if}
</Section>

<style>
  .rows { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
  .rows li { background: var(--card); border: 1px solid var(--line); border-left: 3px solid var(--bad); border-radius: 6px; padding: 10px 14px; }
  .top { display: flex; gap: 12px; align-items: baseline; flex-wrap: wrap; }
  .kind { font-size: var(--fs-s); color: var(--bad); font-weight: 600; white-space: nowrap; }
  .text { flex: 1 1 320px; min-width: 0; }
  .since { color: var(--muted); font-size: var(--fs-s); white-space: nowrap; }
  .next { margin-top: 6px; display: flex; flex-direction: column; gap: 3px; font-size: var(--fs-s); }
  .cmd code { background: var(--track); padding: 1px 6px; border-radius: 4px; margin-right: 6px; }
  .none { margin: 0; color: var(--muted); }
  .notes { margin-top: 10px; color: var(--muted); font-size: var(--fs-s); }
  .notes summary { cursor: pointer; }
  .notes ul { margin: 6px 0 0; padding-left: 18px; }
  .notes .kind { color: var(--muted); }
</style>
