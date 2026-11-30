<script lang="ts">
  import { data } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { colorOf } from "../lib/colors.ts";
  import Section from "./Section.svelte";
  let { colors }: { colors: Record<string, string> } = $props();
  const rows = $derived(data.state!.overflow || []);
  const back = (c: string) => (data.state!.takenBack || []).filter((j) => j.class === c).length;
  // jobs at GitHub no runner took, by the first class they may come to (a controller older than the field sends none)
  const hasGH = $derived(data.state!.untaken !== undefined);
  const gh = (c: string) => (data.state!.untaken || []).filter((j) => j.class === c).length;
</script>

{#if rows.length}
  <Section id="overflow" title={t("sec.overflow")} explain={t("sec.overflow.ex")} count={rows.length}>
    <div class="hscroll box">
      <table>
        <thead><tr><th>{t("ovf.class")}</th><th class="num">{t("ovf.take")}</th><th class="num">{t("ovf.held")}</th><th>{t("ovf.after")}</th><th class="num">{t("ovf.back")}</th>{#if hasGH}<th class="num">{t("ovf.github")}</th>{/if}</tr></thead>
        <tbody>
          {#each rows as o (o.class)}
            <tr>
              <td><span class="sw" style="background:{colorOf(colors, o.class)}"></span>{o.class}</td>
              <td class="num" class:muted={!o.take}>{o.take}</td>
              <td class="num">{o.held}</td>
              <td class="muted">{o.after || "–"}</td>
              <td class="num" class:muted={!back(o.class)}>{back(o.class)}</td>
              {#if hasGH}<td class="num" class:muted={!gh(o.class)} class:warn={gh(o.class) > 0}>{gh(o.class)}</td>{/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </Section>
{/if}

<style>
  .box { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 6px 16px 2px; }
  tr:last-child td { border-bottom: 0; }
  td.warn { color: var(--warn); font-weight: 600; }
  .sw { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 6px; }
</style>
