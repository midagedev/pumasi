<script lang="ts">
  import { data, base } from "../lib/data.svelte.ts";
  import { t, i18n } from "../lib/i18n.svelte.ts";
  import { clock } from "../lib/format.ts";
  import { dur, since, gb } from "../legacy/util.js";
  import { resWord } from "./parts.ts";
  import Facts from "../components/Facts.svelte";
  import Copyable from "../components/Copyable.svelte";
  import History from "../components/History.svelte";
  let { id }: { id: string } = $props();
  const j = $derived(data.jobs.find((x) => "s:" + x.runner === id)!);
  const res = $derived(j.result || j.oomKills ? resWord(j.result, j.oomKills) : j.state || "-");
  const peak = $derived(j.memWorkPeak || j.memPeak);
</script>

<div data-runner={j.runner}>
  <div class="kind">{t("dp.kindLabel")}</div>
  <h3>{j.job || t("dp.unnamed")}</h3>
  <Facts rows={[
    [t("dp.f.result"), res],
    [t("rp.f.runner"), j.runner],
    [t("dp.f.class"), j.class],
    [t("dp.f.host"), j.host],
    [t("dp.f.finished"), j.finishedAt ? clock(j.finishedAt, i18n.lang) + " (" + t("ago", { d: dur(since(j.finishedAt)) }) + ")" : "-"],
    [t("dp.f.waited"), dur(j.waitSec)],
    [t("dp.f.ran"), dur(j.runSec)],
    [t("dp.f.cpu"), j.cpuSec ? j.cpuSec.toFixed(0) + " cpu·s" : "-"],
    [t("dp.f.mem"), (peak ? gb(peak) : "-") + " / " + (j.estMem ? gb(j.estMem) : "-")],
    [t("dp.f.exit"), j.exitCode === null || j.exitCode === undefined ? "-" : String(j.exitCode)],
  ]} />
  <section>
    <h4>{t("p.history")}</h4>
    <History runner={j.runner} job={j.job || ""} />
  </section>
  <section>
    <h4>{t("p.todo")}</h4>
    <Copyable cmd={`curl -s '${base}api/job?runner=${encodeURIComponent(j.runner)}'`} why={t("dp.curlWhy")} />
  </section>
</div>
