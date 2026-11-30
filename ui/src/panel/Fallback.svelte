<script lang="ts">
  // A write the controller has no API for: the same as a command to type.
  import { t } from "../lib/i18n.svelte.ts";
  import Copyable from "../components/Copyable.svelte";
  let { cmd, why, where = "" }: { cmd: string; why: string; where?: string } = $props();
</script>

<div class="note">{why}</div>
<Copyable {cmd} where={where || t("p.onController")} />
