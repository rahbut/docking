<script lang="ts">
  import { fade, scale } from "svelte/transition";
  import { AlertTriangle, ShieldAlert, HelpCircle, X } from "lucide-svelte";
  import { appStore } from "../stores/app.svelte";

  const dialog = $derived(appStore.confirmDialog);

  function handleKeydown(e: KeyboardEvent) {
    if (!dialog) return;
    if (e.key === "Escape") {
      e.preventDefault();
      appStore.resolveConfirm(false);
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if dialog}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    transition:fade={{ duration: 130 }}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => appStore.resolveConfirm(false)}
  >
    <div
      transition:scale={{ duration: 150, start: 0.96 }}
      role="dialog"
      aria-modal="true"
      aria-labelledby="confirm-dialog-title"
      tabindex="-1"
      class="shadow-box big-padding w-full max-w-md flex flex-col gap-5 border border-slate-200 dark:border-[#1d2634]"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-start gap-3.5">
        <div
          class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border {dialog.tone === 'warning'
            ? 'border-amber-500/30 bg-amber-500/12 text-[#f8a306]'
            : dialog.tone === 'primary'
              ? 'border-[#74c2ff]/30 bg-[#74c2ff]/12 text-[#74c2ff]'
              : 'border-rose-500/30 bg-rose-500/12 text-rose-400'}"
        >
          {#if dialog.tone === "warning"}
            <ShieldAlert class="h-5 w-5" />
          {:else if dialog.tone === "primary"}
            <HelpCircle class="h-5 w-5" />
          {:else}
            <AlertTriangle class="h-5 w-5" />
          {/if}
        </div>

        <div class="min-w-0 flex-1">
          <h3
            id="confirm-dialog-title"
            class="text-[17px] font-semibold text-slate-900 dark:text-[#f0f6fc]"
          >
            {dialog.title}
          </h3>
          <p class="mt-1.5 text-[14px] leading-relaxed text-slate-600 dark:text-[#b1b8c0] break-words">
            {dialog.message}
          </p>
        </div>

        <button
          type="button"
          class="rounded-lg p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-[#161b22] dark:hover:text-[#f0f6fc] cursor-pointer"
          aria-label="Close"
          onclick={() => appStore.resolveConfirm(false)}
        >
          <X class="h-4 w-4" />
        </button>
      </div>

      <div class="flex items-center justify-end gap-2.5 pt-1">
        <button
          type="button"
          class="btn btn-normal"
          onclick={() => appStore.resolveConfirm(false)}
        >
          {dialog.cancelLabel ?? "Cancel"}
        </button>
        <button
          type="button"
          class="btn {dialog.tone === 'primary'
            ? 'btn-primary'
            : dialog.tone === 'warning'
              ? 'btn-warning'
              : 'btn-danger'}"
          onclick={() => appStore.resolveConfirm(true)}
        >
          {dialog.confirmLabel ?? "Confirm"}
        </button>
      </div>
    </div>
  </div>
{/if}
