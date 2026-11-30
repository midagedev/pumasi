<script lang="ts">
  import { data, base } from "../lib/data.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import Copyable from "../components/Copyable.svelte";
  import FindingCard from "../components/FindingCard.svelte";
</script>

<div>
  <div class="kind">{t("xp.kindLabel")}</div>
  <h3>{t("xp.title")}</h3>
  <div class="note">{t("xp.note")}</div>
  <Copyable cmd={`curl -s '${base}api/explain'`} why={t("xp.curlWhy")} />
  <section><pre class="log">{data.explainText || t("app.loading")}</pre></section>
  <section>
    <h4>{t("xp.findings")}</h4>
    {#each data.findings as f, i (i)}<FindingCard {f} />{:else}<div class="note">{t("xp.nothing")}</div>{/each}
  </section>
</div>
