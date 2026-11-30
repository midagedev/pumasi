<script lang="ts">
  import { data, refresh } from "../lib/data.svelte.ts";
  import { select } from "../lib/ui.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { dur } from "../legacy/util.js";
  import { jobKey, jobOfRow, lineWhy } from "../lib/derive.ts";
  import { write } from "../lib/write.svelte.ts";
  import Lvl from "../components/Lvl.svelte";
  import TokenField from "../components/TokenField.svelte";
  import RuleForm from "./RuleForm.svelte";
  import Fallback from "./Fallback.svelte";
  /* eslint-disable @typescript-eslint/no-explicit-any */
  const s = $derived(data.state!);
  const p = $derived(data.prio);
  const rows = $derived.by(() => {
    const r: any[] = (p && p.line ? p.line.slice() : (s.waitingJobs || []).map((j) => ({ name: j.job, class: j.class, level: j.expedited ? "expedite" : j.level || "normal", position: j.position, waited: dur(j.waitedSeconds), why: j.ranked || j.reason || "by its age", githubJobId: j.githubJobId, _j: j })));
    return r.sort((a, b) => (a.position || 1e9) - (b.position || 1e9));
  });
  const whys = $derived(lineWhy(rows));
  const whyOf = (r: any) => {
    const w = whys.get(r);
    if (!w) return "";
    return w.behind !== undefined ? t("pp.behind", { j: w.behind || t("jp.older"), c: w.cls || "" }) : w.text || "";
  };
  const rules = $derived<any[]>((p && p.rules) || []);
  const exp = $derived<any[]>((p && p.expedited) || []);
  const open = (r: any) => { const j = jobOfRow(r, s); if (j) select({ kind: "job", id: jobKey(j) }); };
  let ruleErr = $state("");
  let ruleMissing = $state("");
  async function remove(id: string) {
    const res = await write("DELETE", "priority/rules/" + encodeURIComponent(id));
    ruleErr = ""; ruleMissing = "";
    if (res.ok) refresh(); else if (res.missing) ruleMissing = `pumasi priority rm ${id}`; else ruleErr = res.error || "";
  }
</script>

<div>
  <div class="kind">{t("pp.kindLabel")}</div>
  <h3>{t("pp.title")}</h3>
  {#if !p}<div class="note">{data.prioMissing ? t("pp.noApi") : t("app.loading")}</div>{/if}
  {#if exp.length}
    <section>
      <h4>{t("pp.expedited")}</h4>
      <ul class="rows">
        {#each exp as e, i (i)}
          <li><button type="button" data-job-id={e.githubJobId || undefined} onclick={() => open(e)}>
            <span><Lvl level="expedite" expedited /> {e.name}</span><span>{e.class}{e.ahead ? " · " + t("pp.ahead", { n: e.ahead }) : ""}</span>
          </button></li>
        {/each}
      </ul>
    </section>
  {/if}
  <section>
    <h4>{t("pp.order", { n: rows.length })}</h4>
    {#if rows.length}
      <ol class="line">
        {#each rows as r, i (i)}
          <li><button type="button" data-job-id={r.githubJobId || undefined} data-class={r.class} onclick={() => open(r)}>
            <div class="top"><b>#{r.position || "-"}</b>{#if r.level && r.level !== "normal"}<Lvl level={r.level} expedited={r.level === "expedite" && /^expedited/.test(r.why || "")} />{/if}<span>{r.name || "-"}</span><span class="note right">{r.class} · {r.waited || ""}</span></div>
            <div class="note">{[r.why, whyOf(r)].filter(Boolean).join(" · ")}</div>
          </button></li>
        {/each}
      </ol>
    {:else}<div class="note">{t("pp.nothing")}</div>{/if}
  </section>
  <section>
    <h4>{t("pp.mode")}</h4>
    <div class="act"><button type="button" class="secondary" onclick={() => select({ kind: "mode" })}>{t("pp.modeBtn", { m: (p && p.mode && p.mode.name) || "normal" })}</button></div>
  </section>
  <section>
    <h4>{t("pp.rules")}{p && p.headStart ? " · " + t("pp.headStart", { d: p.headStart }) : ""}</h4>
    {#if rules.length}
      <ul class="rules">
        {#each rules as r (r.id)}
          <li data-rule={r.id}>
            <span class="lvl {r.level}">{t(("lvl." + r.level) as "lvl.high")}</span>
            <span class="mono">{Object.entries(r.match || {}).map(([k, v]) => `${k}: ${v}`).join(", ")}</span>
            <span class="note right">{r.source === "file" ? "pumasi.yaml 🔒" : r.expires ? t("pp.until", { t: clock(r.expires, i18n.lang) }) : t("pp.runtime")}</span>
            {#if r.source !== "file"}<button type="button" class="copy" data-action="rule-remove" onclick={() => remove(r.id)}>{t("pp.remove")}</button>{/if}
          </li>
        {/each}
      </ul>
    {:else}<div class="note">{t("pp.noRules")}</div>{/if}
    {#if ruleErr}<div class="err">{ruleErr}</div>{/if}
    {#if ruleMissing}<Fallback cmd={ruleMissing} why={t("pp.noRulesApi")} />{/if}
    <RuleForm />
  </section>
  <TokenField />
</div>
