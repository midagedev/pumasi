<script lang="ts">
  // A command (or a config line) to type, with a button that copies it.
  import { t } from "../lib/i18n.svelte.ts";
  let { cmd, where = "", why = "" }: { cmd: string; where?: string; why?: string } = $props();
  let done = $state(false);
  function copy() {
    const ok = () => { done = true; setTimeout(() => (done = false), 1400); };
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(cmd).then(ok, () => fallback(ok));
    else fallback(ok);
  }
  function fallback(ok: () => void) {
    const ta = document.createElement("textarea");
    ta.value = cmd;
    ta.style.cssText = "position:fixed;left:-9999px";
    document.body.append(ta);
    ta.select();
    try { document.execCommand("copy"); ok(); } catch { /* nothing to do */ }
    ta.remove();
  }
</script>

<div class="step">
  <code>{cmd}</code>
  <button type="button" class="copy" class:done aria-label="{t('copy')} {cmd}" onclick={copy}>{done ? t("copied") : t("copy")}</button>
  {#if where || why}<small>{[where, why].filter(Boolean).join(" · ")}</small>{/if}
</div>
