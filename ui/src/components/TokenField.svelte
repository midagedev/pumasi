<script lang="ts">
  // Who a change is recorded as made by (optional), and the controller's token:
  // asked for off loopback, after a write was refused for it, or when one is
  // kept already. In a host page's frame (?embed=1) neither: its proxy says
  // who writes and sends the token.
  import { auth, embedded, keepToken, keepWriter, loopback } from "../lib/write.svelte.ts";
  import { t } from "../lib/i18n.svelte.ts";
  import { tokenText } from "../legacy/util.js";
  const show = $derived(!loopback || auth.asked || !!auth.token);
</script>

{#if !embedded()}
  <div class="who">
    <div class="step"><input type="text" name="writer" maxlength="32" placeholder={t("tok.name")} aria-label={t("tok.nameLabel")} value={auth.writer} onchange={(e) => keepWriter(e.currentTarget.value)} /></div>
    {#if show}
      <div class="step" data-token-field>
        <input type="password" name="token" placeholder={t("tok.token")} aria-label={t("tok.tokenLabel")} value={auth.token} onchange={(e) => keepToken(e.currentTarget.value)} />
        <small data-token-hint>{tokenText(loopback, auth.asked, !!auth.token)}</small>
      </div>
    {/if}
  </div>
{/if}
