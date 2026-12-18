<script lang="ts">
  import { Search, Play, Square, RotateCw, Box } from "lucide-svelte";
  import { api, formatBytes, formatImageRef, type ContainerSummary } from "../lib/api/client";
  import { appStore, extractLinksFromContainer } from "../lib/stores/app.svelte";
  import StatusPill from "../lib/components/StatusPill.svelte";
  import Sparkline from "../lib/components/Sparkline.svelte";
  import PortPills from "../lib/components/PortPills.svelte";

  interface Props {
    embedded?: boolean;
  }
  let { embedded = false }: Props = $props();

  let search = $state("");
  let filter = $state<"all" | "running" | "stopped" | "standalone">("all");
  let busyId = $state<string | null>(null);

  const filtered = $derived(
    appStore.containers.filter((c) => {
      if (filter === "running" && c.state !== "running") return false;
      if (filter === "stopped" && c.state === "running") return false;
      if (filter === "standalone" && c.stack) return false;
      const q = search.trim().toLowerCase();
      if (!q) return true;
      return (
        c.name.toLowerCase().includes(q) ||
        c.image.toLowerCase().includes(q) ||
        (c.stack ?? "").toLowerCase().includes(q)
      );
    }),
  );

  function liveStats(c: ContainerSummary) {
    const live = appStore.statsByContainer[c.id];
    return {
      cpuPct: live?.cpuPct ?? c.cpuPct ?? 0,
      memUsage: live?.memUsage ?? c.memUsage ?? 0,
      memPct: live?.memPct ?? c.memPct ?? 0,
    };
  }

  async function doAction(
    e: MouseEvent,
    id: string,
    action: "start" | "stop" | "restart",
  ) {
    e.stopPropagation();
    busyId = id;
    try {
      await api.containerAction(id, action, appStore.envId);
      await appStore.refreshAll();
    } finally {
      busyId = null;
    }
  }
</script>

<div class="flex flex-col gap-5">
  {#if !embedded}
    <div>
      <h1>Containers</h1>
      <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
        All Compose-managed and standalone containers with live CPU &amp; RAM sparklines.
      </p>
    </div>
  {/if}

  <!-- Search + Filter Pills -->
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="relative w-full max-w-md">
      <Search class="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
      <input
        bind:value={search}
        placeholder="Search by container, image, or stack..."
        class="input-field pl-10!"
      />
    </div>

    <div class="flex items-center gap-1.5">
      {#each ["all", "running", "stopped", "standalone"] as const as f}
        <button
          class="pill-tab capitalize {filter === f ? 'active' : ''}"
          onclick={() => (filter = f)}
        >
          {f}
        </button>
      {/each}
    </div>
  </div>

  <!-- Calm 5-column list -->
  <div class="shadow-box big-padding overflow-x-auto">
    {#if filtered.length === 0}
      <div class="flex flex-col items-center justify-center py-14 text-center">
        <Box class="h-10 w-10 text-slate-400 dark:text-[#575c62] mb-3" />
        <p class="text-[16px] font-medium text-slate-900 dark:text-[#f0f6fc]">
          No containers match this filter
        </p>
      </div>
    {:else}
      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[820px]">
        <div
          class="grid grid-cols-12 gap-4 px-4 pb-2.5 text-[13px] font-medium text-slate-500 dark:text-[#575c62]"
        >
          <div class="col-span-3">Name / Stack</div>
          <div class="col-span-2">Status</div>
          <div class="col-span-3">Live CPU / RAM</div>
          <div class="col-span-2">Ports / Image</div>
          <div class="col-span-2 text-right">Actions</div>
        </div>

        {#each filtered as c (c.id)}
          {@const st = liveStats(c)}
          {@const links = extractLinksFromContainer(c, appStore.activePublicHost)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="calm-row grid grid-cols-12 items-center gap-4 px-4 py-3 cursor-pointer"
            onclick={() =>
              appStore.navigate({ page: "container-detail", envId: appStore.envId, id: c.id })}
          >
            <div class="col-span-3 min-w-0">
              <div class="truncate text-[15px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                {c.name}
              </div>
              <div class="text-[13px] text-slate-500 dark:text-[#575c62] truncate">
                {#if c.stack}
                  Stack: <span class="text-[#74c2ff]">{c.stack}</span>
                {:else}
                  Standalone · <span class="font-mono">{c.shortId}</span>
                {/if}
              </div>
            </div>

            <div class="col-span-2">
              <StatusPill status={c.state} health={c.health} />
            </div>

            <div class="col-span-3 grid grid-cols-2 gap-3">
              {#if c.state === "running"}
                <Sparkline
                  label="CPU"
                  valueText="{st.cpuPct.toFixed(1)}%"
                  points={appStore.cpuHistoryByContainer[c.id] ?? [st.cpuPct]}
                  minCeiling={5}
                  formatPoint={(v) => `${v.toFixed(1)}%`}
                  compact
                />
                <Sparkline
                  label="RAM"
                  valueText={formatBytes(st.memUsage)}
                  points={appStore.memBytesHistoryByContainer[c.id] ?? [st.memUsage]}
                  minCeiling={1024 * 1024}
                  formatPoint={formatBytes}
                  accent="mint"
                  compact
                />
              {:else}
                <span class="text-[13px] text-slate-400 dark:text-[#575c62]">—</span>
              {/if}
            </div>

            <div class="col-span-2 min-w-0 flex flex-col gap-1">
              <PortPills {links} maxVisible={2} />
              <div class="truncate font-mono text-[12px] text-slate-500 dark:text-[#575c62]" title={c.image}>
                {formatImageRef(c.image)}
              </div>
            </div>

            <div class="col-span-2 flex items-center justify-end gap-1.5">
              {#if c.state === "running"}
                <button
                  class="btn btn-normal btn-sm"
                  title="Restart"
                  disabled={busyId === c.id}
                  onclick={(e) => doAction(e, c.id, "restart")}
                >
                  <RotateCw class="h-3.5 w-3.5" />
                </button>
                <button
                  class="btn btn-normal btn-sm"
                  title="Stop"
                  disabled={busyId === c.id}
                  onclick={(e) => doAction(e, c.id, "stop")}
                >
                  <Square class="h-3.5 w-3.5" />
                </button>
              {:else}
                <button
                  class="btn btn-primary btn-sm"
                  title="Start"
                  disabled={busyId === c.id}
                  onclick={(e) => doAction(e, c.id, "start")}
                >
                  <Play class="h-3.5 w-3.5" />
                  Start
                </button>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>
