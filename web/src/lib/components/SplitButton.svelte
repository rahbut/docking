<script lang="ts">
  import type { Snippet } from "svelte";
  import { ChevronDown } from "lucide-svelte";

  export interface SplitMenuItem {
    label: string;
    description?: string;
    disabled?: boolean;
    tone?: "default" | "danger";
    onclick: () => void;
  }

  interface Props {
    onclick: () => void;
    items: SplitMenuItem[];
    disabled?: boolean;
    title?: string;
    size?: "md" | "sm";
    variant?: "normal" | "warning";
    menuWidth?: string;
    children: Snippet;
  }

  let {
    onclick,
    items,
    disabled = false,
    title = "",
    size = "md",
    variant = "normal",
    menuWidth = "w-60",
    children,
  }: Props = $props();

  let open = $state(false);
  let rootEl: HTMLDivElement | null = $state(null);

  function handleWindowClick(e: MouseEvent) {
    if (!open) return;
    if (rootEl && !rootEl.contains(e.target as Node)) {
      open = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (open && e.key === "Escape") {
      open = false;
    }
  }

  function selectItem(item: SplitMenuItem) {
    if (item.disabled) return;
    open = false;
    item.onclick();
  }
</script>

<svelte:window onclick={handleWindowClick} onkeydown={handleKeydown} />

<div bind:this={rootEl} class="relative inline-flex items-stretch">
  <button
    type="button"
    class="btn {variant === 'warning' ? 'btn-warning' : 'btn-normal'} {size === 'sm' ? 'btn-sm' : ''} rounded-r-none!"
    {disabled}
    {title}
    {onclick}
  >
    {@render children()}
  </button>
  <button
    type="button"
    class="btn {variant === 'warning' ? 'btn-warning border-l! border-l-black/15!' : 'btn-normal -ml-px'} {size === 'sm' ? 'btn-sm px-2!' : 'px-2.5!'} rounded-l-none!"
    aria-haspopup="menu"
    aria-expanded={open}
    aria-label="More options"
    {disabled}
    onclick={(e) => {
      e.stopPropagation();
      open = !open;
    }}
  >
    <ChevronDown class="h-3.5 w-3.5 transition-transform {open ? 'rotate-180' : ''}" />
  </button>

  {#if open}
    <div
      role="menu"
      class="absolute right-0 top-full mt-1.5 {menuWidth} rounded-xl border border-slate-200 dark:border-[#1d2634] bg-white dark:bg-[#0d1117] shadow-xl py-1 z-50"
    >
      {#each items as item}
        <button
          type="button"
          role="menuitem"
          disabled={item.disabled}
          class="w-full text-left px-3.5 py-2 transition-colors cursor-pointer disabled:opacity-50 disabled:pointer-events-none hover:bg-slate-50 dark:hover:bg-[#161b22]"
          onclick={() => selectItem(item)}
        >
          <div
            class="text-[13.5px] font-medium {item.tone === 'danger'
              ? 'text-rose-500 dark:text-rose-400'
              : 'text-slate-900 dark:text-[#f0f6fc]'}"
          >
            {item.label}
          </div>
          {#if item.description}
            <div class="text-[12px] text-slate-500 dark:text-[#575c62] mt-0.5 leading-snug">
              {item.description}
            </div>
          {/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
