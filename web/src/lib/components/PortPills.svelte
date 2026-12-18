<script lang="ts">
  import { ExternalLink } from "lucide-svelte";
  import type { EndpointLink } from "../stores/app.svelte";

  interface Props {
    links: EndpointLink[];
    maxVisible?: number;
  }

  let { links, maxVisible = 4 }: Props = $props();

  const visible = $derived(links.slice(0, maxVisible));
  const extra = $derived(Math.max(0, links.length - maxVisible));
</script>

{#if visible.length > 0}
  <div class="flex flex-wrap items-center gap-1.5">
    {#each visible as link (link.url)}
      <a
        href={link.url}
        target="_blank"
        rel="noopener noreferrer"
        onclick={(e) => e.stopPropagation()}
        class="inline-flex items-center gap-1 rounded-lg border px-2 py-0.5 font-mono text-[12.5px] transition {link.kind ===
        'proxy'
          ? 'border-[#74c2ff]/35 bg-[#74c2ff]/10 text-[#3b9be8] dark:text-[#74c2ff] hover:bg-[#74c2ff]/20'
          : 'border-slate-200 dark:border-[#1d2634] bg-slate-50 dark:bg-[#070a10] text-slate-700 dark:text-[#b1b8c0] hover:border-[#86e6a9]/50 hover:text-slate-900 dark:hover:text-[#f0f6fc]'}"
        title="Open {link.url}"
      >
        <span>{link.label}</span>
        <ExternalLink class="h-3 w-3 opacity-70" />
      </a>
    {/each}
    {#if extra > 0}
      <span class="text-[12px] font-mono text-slate-500 dark:text-[#575c62]">
        +{extra}
      </span>
    {/if}
  </div>
{/if}
