<script lang="ts">
  // Run next (expedite) and put back: POST/DELETE api/expedite. A controller
  // without the API gets the same as a command to type.
  import { untrack } from "svelte";
  import { data, refresh } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { write } from "../lib/write.svelte.ts";
  import { jobKey, jobRef } from "../lib/derive.ts";
  import TokenField from "../components/TokenField.svelte";
  import Fallback from "./Fallback.svelte";
  import { answered } from "./answers.ts";
  import type { WaitingJob } from "../lib/types.ts";
  let { j, press = false }: { j: WaitingJob; press?: boolean } = $props();
  const ref = $derived(jobRef(j, data.state!));
  const key = $derived(jobKey(j));
  // the panel is drawn anew for another job ({#key}): the answer kept for this one
  let msg = $state(untrack(() => answered.get(jobKey(j)) || ""));
  let missing = $state("");
  async function go(clear: boolean) {
    const r0 = ref;
    if (!r0 || (clear && !r0.query)) { msg = t("ex.noId"); return; }
    missing = "";
    msg = clear ? t("ex.puttingBack") : t("ex.expediting");
    const r = clear ? await write("DELETE", "expedite?job=" + encodeURIComponent(r0.query)) : await write("POST", "expedite", r0.body);
    if (r.ok) {
      const x = r.data || {};
      const where = x.pending ? t("ex.pending", { c: x.class }) : x.position ? t("ex.place", { n: x.position }) : t("ex.up");
      msg = clear ? t("ex.back") : (x.already ? t("ex.already") : t("ex.done")) + ": " + where + (x.note ? " — " + x.note : "");
      answered.set(key, msg);
      refresh();
    } else if (r.missing) {
      msg = "";
      missing = clear ? `pumasi expedite --clear ${r0.cli}` : `pumasi expedite ${r0.cli}`;
    } else msg = r.error || "";
  }
  // "Run next" on a waiting row opens the job and presses this at once
  let pressed = false;
  $effect(() => { if (press && !pressed && !j.expedited) { pressed = true; go(false); } });
</script>

<div>
  <div class="note">{j.expedited ? t("ex.isNote") : t("ex.note")}</div>
  <div class="act">
    {#if j.expedited}<button type="button" class="secondary" data-action="unexpedite" onclick={() => go(true)}>{t("ex.putBack")}</button>
    {:else}<button type="button" class="primary" data-action="expedite" onclick={() => go(false)}>{t("ex.runNext")}</button>{/if}
  </div>
  <div class="note" data-answer>{msg}</div>
  {#if missing}<Fallback cmd={missing} why={t("ex.noApi")} />{/if}
  <TokenField />
</div>
