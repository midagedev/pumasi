<script lang="ts">
  import { data, refresh } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { write } from "../lib/write.svelte.ts";
  import TokenField from "../components/TokenField.svelte";
  import Fallback from "./Fallback.svelte";
  const m = $derived((data.prio && data.prio.mode) || { name: "normal" });
  let msg = $state("");
  let missing = $state("");
  async function set(name: string, forDur?: string) {
    msg = "…";
    missing = "";
    const r = await write("POST", "mode", forDur ? { name, for: forDur } : { name });
    // the controller answers with the mode itself: {name, until, by, at}
    if (r.ok) {
      const x = (r.data && (r.data.name ? r.data : r.data.mode)) || { name };
      msg = t("mp.now", { m: x.name }) + (x.until ? " " + t("mp.until", { t: clock(x.until, i18n.lang) }) : "");
      refresh();
    } else if (r.missing) { msg = ""; missing = name === "normal" ? "pumasi mode normal" : `pumasi mode ${name} --for ${forDur}`; }
    else msg = r.error || "";
  }
</script>

<div>
  <div class="kind">{t("mp.kindLabel")}</div>
  <h3>{m.name === "normal" ? t("mp.normal") : m.name}</h3>
  {#if m.until}<div class="note">{t("mp.until", { t: clock(m.until, i18n.lang) })}{m.by ? " · " + t("mp.by", { b: m.by }) : ""}</div>{/if}
  <div class="note">{t("mp.note")}</div>
  <div class="act">
    {#each ["30m", "1h", "2h"] as d (d)}<button type="button" class="primary" data-action="mode-high-only" onclick={() => set("high-only", d)}>{t("mp.highFor", { d })}</button>{/each}
    <button type="button" class="secondary" data-action="mode-normal" onclick={() => set("normal")}>{t("mp.toNormal")}</button>
  </div>
  {#if msg}<div class="note" data-answer>{msg}</div>{/if}
  {#if missing}<Fallback cmd={missing} why={t("mp.noApi")} />{/if}
  <TokenField />
</div>
