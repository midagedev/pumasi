<script lang="ts">
  // CI watch: when the cores fill, what got slower or bigger and since which commit, the limits crossed.
  import { t, i18n, kindName } from "../lib/i18n.svelte.ts";
  import { pctText, type CI } from "../lib/derive.ts";
  let { m, max }: { m: CI; max: number } = $props();
  const fc = $derived(m.fill ? t("ci.fill", { w: m.fill.weeks }) + (m.fill.soon ? ` (${m.fill.soon}–${m.fill.late})` : "") : m.flat ? t("ci.flat") : "");
  const growth = $derived(m.growth ? t("ci.growth", { p: (m.growth.pct >= 0 ? "+" : "") + m.growth.pct }) + (m.growth.cores ? " · " + t(m.growth.lent ? "ci.busiestLent" : "ci.busiest", { u: m.growth.used, c: m.growth.cores }) : "") : "");
  const day = (at: string) => new Date(at).toLocaleDateString(i18n.lang === "ko" ? "ko-KR" : "en", { month: "short", day: "numeric" });
</script>

{#if fc || growth}<div class="ci-fc">{#if fc}<b>{fc}</b>{/if}{#if growth}<span class="muted">{(fc ? " · " : "") + growth}</span>{/if}</div>{/if}
<h4>{t("ci.changes")}</h4>
{#if m.items.length}
  <ul class="ci-list">
    {#each m.items.slice(0, max) as it, i (i)}
      <li data-ci={it.kind} data-job={it.job}>
        <div class="ci-l1"><span class="ci-tag {it.kind}">{t(("ci.k." + it.kind) as "ci.k.slower")}</span><b>{it.job}</b><span class="ci-n {it.kind}">{(it.metric === "memory" ? t("ci.memory") : t("ci.time")) + " " + pctText(it.ratio)}</span><span class="muted">{it.from} → {it.to}</span></div>
        {#if it.kind === "growing"}<div class="ci-l2 muted">{t("ci.slowly", { d: it.days || 0 })}</div>
        {:else}
          <div class="ci-l2">{t("ci.since")}
            {#if it.pr}<a href={it.prURL} target="_blank" rel="noopener">PR #{it.pr}</a>{/if}{#if it.pr && it.sha}{" · "}{/if}{#if it.sha}<a href={it.shaURL} target="_blank" rel="noopener" class="mono">{it.sha.slice(0, 7)}</a>{/if}
            {#if it.likely}<span>({t("ci.likely")} <a href={it.likelyURL} target="_blank" rel="noopener">PR #{it.likely}</a>)</span>{/if}
            {#if it.at}<span class="muted">{" · " + day(it.at)}</span>{/if}
            {#if it.step}<span class="muted">{" · " + t("ci.step") + " " + it.step}</span>{/if}
            {#if it.also && it.also.length}<span class="muted">{" · " + it.also.join(", ")}</span>{/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{:else}<div class="note">{t("ci.noChange")}</div>{/if}
{#if m.items.length > max}<div class="note">{t("ci.more", { n: m.items.length - max })}</div>{/if}
<h4>{t("ci.limits")}</h4>
{#if m.alarms.length}
  <ul class="ci-list">
    {#each m.alarms as a, i (i)}<li data-kind={a.kind}><div class="ci-l1"><span class="ci-tag slower">{kindName(a.kind)}</span><span>{a.detail}</span></div></li>{/each}
  </ul>
{:else}<div class="note">{t("ci.noLimit")}</div>{/if}
