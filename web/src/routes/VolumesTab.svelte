<script lang="ts">
  import { onMount } from "svelte";
  import { Search, Plus, Trash2, Sparkles, HardDrive, X, RefreshCw } from "lucide-svelte";
  import { api, formatBytes, type VolumeDetail, type VolumeSummary } from "../lib/api/client";
  import { appStore } from "../lib/stores/app.svelte";
  import FileBrowser from "../lib/components/FileBrowser.svelte";
  import SplitButton from "../lib/components/SplitButton.svelte";

  let volumes = $state<VolumeSummary[]>([]);
  let loading = $state(true);
  let search = $state("");
  let filter = $state<"all" | "used" | "unused" | "anonymous">("all");
  let notice = $state("");
  let errorMsg = $state("");

  function isAnonymous(v: VolumeSummary): boolean {
    if (typeof v.anonymous === "boolean") return v.anonymous;
    return Boolean(v.labels && "com.docker.volume.anonymous" in v.labels);
  }

  // Create volume modal
  let createOpen = $state(false);
  let newName = $state("");
  let newDriver = $state("local");
  let creating = $state(false);

  // Inspect / Files modal
  let inspected = $state<VolumeDetail | null>(null);
  let modalTab = $state<"files" | "inspect">("files");

  const filtered = $derived(
    volumes.filter((v) => {
      if (filter === "used" && !v.inUse) return false;
      if (filter === "unused" && v.inUse) return false;
      if (filter === "anonymous" && !isAnonymous(v)) return false;
      const q = search.trim().toLowerCase();
      if (!q) return true;
      return (
        v.name.toLowerCase().includes(q) ||
        v.driver.toLowerCase().includes(q) ||
        v.containers.some((c) => c.toLowerCase().includes(q))
      );
    }),
  );

  async function loadVolumes() {
    loading = true;
    errorMsg = "";
    try {
      const res = await api.listVolumes(appStore.envId);
      volumes = res.volumes ?? [];
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to load volumes";
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    void loadVolumes();
  });

  async function handleCreate(e: SubmitEvent) {
    e.preventDefault();
    creating = true;
    errorMsg = "";
    try {
      await api.createVolume(newName.trim(), newDriver.trim() || "local", appStore.envId);
      createOpen = false;
      newName = "";
      newDriver = "local";
      await loadVolumes();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to create volume";
    } finally {
      creating = false;
    }
  }

  async function handleRemove(e: MouseEvent, v: VolumeSummary) {
    e.stopPropagation();
    const ok = await appStore.confirm({
      title: "Delete volume",
      message: `Delete volume "${v.name}"? All data stored inside this volume will be permanently lost.`,
      confirmLabel: "Delete Volume",
      tone: "danger",
    });
    if (!ok) return;
    errorMsg = "";
    try {
      await api.removeVolume(v.name, false, appStore.envId);
      await loadVolumes();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to remove volume";
    }
  }

  async function handlePrune(all: boolean) {
    const ok = await appStore.confirm({
      title: all ? "Prune all unused volumes" : "Prune anonymous volumes",
      message: all
        ? "Remove all unused Docker volumes, including named volumes? All data stored inside them will be permanently lost."
        : "Remove all unused anonymous Docker volumes? Named volumes will be kept, and data inside removed anonymous volumes will be permanently lost.",
      confirmLabel: all ? "Prune All" : "Prune Anonymous",
      tone: all ? "danger" : "warning",
    });
    if (!ok) return;
    errorMsg = "";
    notice = "";
    try {
      const res = await api.pruneVolumes(all, appStore.envId);
      await loadVolumes();
      const unit = res.deletedCount === 1 ? "volume" : "volumes";
      if (!all && res.deletedCount === 0 && volumes.some((v) => !v.inUse)) {
        notice =
          'No unused anonymous volumes to prune · Use "Prune All Unused" from the dropdown to remove named volumes';
      } else {
        notice = `Pruned ${res.deletedCount} ${unit} · Reclaimed ${formatBytes(res.spaceReclaimed)}`;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Prune failed";
    }
  }

  async function openInspect(v: VolumeSummary) {
    modalTab = "files";
    try {
      inspected = await api.inspectVolume(v.name, appStore.envId);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to inspect volume";
    }
  }
</script>

<div class="flex flex-col gap-5">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="relative w-full max-w-md">
      <Search class="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
      <input bind:value={search} placeholder="Search volumes..." class="input-field pl-10!" />
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <div class="flex items-center gap-1 mr-2">
        {#each ["all", "used", "unused", "anonymous"] as const as f}
          <button
            class="pill-tab capitalize {filter === f ? 'active' : ''}"
            onclick={() => (filter = f)}
          >
            {f}
          </button>
        {/each}
      </div>
      <SplitButton
        size="sm"
        title="Remove unused anonymous volumes"
        onclick={() => handlePrune(false)}
        items={[
          {
            label: "Prune Anonymous",
            description: "Remove unused anonymous volumes only",
            onclick: () => handlePrune(false),
          },
          {
            label: "Prune All Unused",
            description: "Remove every unused volume, including named volumes",
            tone: "danger",
            onclick: () => handlePrune(true),
          },
        ]}
      >
        <Sparkles class="h-3.5 w-3.5" />
        Prune
      </SplitButton>
      <button class="btn btn-primary btn-sm" onclick={() => (createOpen = true)}>
        <Plus class="h-3.5 w-3.5" />
        New Volume
      </button>
      <button class="btn btn-normal btn-sm px-2!" title="Refresh" onclick={loadVolumes}>
        <RefreshCw class="h-3.5 w-3.5" />
      </button>
    </div>
  </div>

  {#if notice}
    <div class="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-4 py-3 text-[14px] text-emerald-300">
      {notice}
    </div>
  {/if}
  {#if errorMsg}
    <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-3 text-[14px] text-rose-400">
      {errorMsg}
    </div>
  {/if}

  <div class="shadow-box big-padding overflow-x-auto">
    {#if loading}
      <div class="py-12 text-center text-slate-500">Loading volumes...</div>
    {:else if filtered.length === 0}
      <div class="py-12 text-center text-slate-500">No volumes match this filter.</div>
    {:else}
      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[740px]">
        <div class="grid grid-cols-12 gap-4 px-4 pb-2.5 text-[13px] font-medium text-slate-500 dark:text-[#575c62]">
          <div class="col-span-4">Volume Name</div>
          <div class="col-span-2">Driver</div>
          <div class="col-span-3">Attached Containers</div>
          <div class="col-span-2">Mountpoint</div>
          <div class="col-span-1 text-right">Actions</div>
        </div>

        {#each filtered as v (v.name)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="calm-row grid grid-cols-12 items-center gap-4 px-4 py-3 cursor-pointer"
            onclick={() => openInspect(v)}
          >
            <div class="col-span-4 min-w-0">
              <div class="truncate font-mono text-[14px] font-medium text-slate-900 dark:text-[#f0f6fc]" title={v.name}>
                {v.name}
              </div>
            </div>

            <div class="col-span-2 font-mono text-[13px] text-slate-500 dark:text-[#b1b8c0]">
              {v.driver}
            </div>

            <div class="col-span-3 min-w-0">
              {#if v.inUse}
                <span class="inline-flex items-center rounded-full border border-emerald-500/30 bg-emerald-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-emerald-400">
                  {v.containers.slice(0, 2).join(", ")}{v.containers.length > 2 ? ` +${v.containers.length - 2}` : ""}
                </span>
              {:else if isAnonymous(v)}
                <span class="inline-flex items-center rounded-full border border-amber-500/30 bg-amber-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-amber-400">
                  Anonymous
                </span>
              {:else}
                <span class="inline-flex items-center rounded-full border border-slate-500/30 bg-slate-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-slate-400">
                  Unused
                </span>
              {/if}
            </div>

            <div class="col-span-2 truncate font-mono text-[12px] text-slate-500 dark:text-[#575c62]" title={v.mountpoint}>
              {v.mountpoint}
            </div>

            <div class="col-span-1 flex justify-end">
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Remove volume"
                disabled={v.inUse}
                onclick={(e) => handleRemove(e, v)}
              >
                <Trash2 class="h-3.5 w-3.5 text-rose-400" />
              </button>
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

<!-- Create Volume Modal -->
{#if createOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (createOpen = false)}
  >
    <div class="shadow-box big-padding w-full max-w-md" onclick={(e) => e.stopPropagation()}>
      <div class="flex items-center justify-between mb-4">
        <h2>Create Volume</h2>
        <button class="btn btn-normal btn-sm" onclick={() => (createOpen = false)}>
          <X class="h-4 w-4" />
        </button>
      </div>
      <form class="flex flex-col gap-4" onsubmit={handleCreate}>
        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="vol-name">Volume Name</label>
          <input id="vol-name" class="input-field font-mono" bind:value={newName} placeholder="app_data" required />
        </div>
        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="vol-driver">Driver</label>
          <input id="vol-driver" class="input-field font-mono" bind:value={newDriver} />
        </div>
        <div class="flex justify-end gap-2 mt-2">
          <button type="button" class="btn btn-normal" onclick={() => (createOpen = false)}>Cancel</button>
          <button type="submit" class="btn btn-primary" disabled={creating}>
            {creating ? "Creating..." : "Create"}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Volume Files & Inspect Modal -->
{#if inspected}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (inspected = null)}
  >
    <div
      class="shadow-box big-padding w-full max-w-5xl max-h-[88vh] flex flex-col gap-4 overflow-y-auto"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-center justify-between gap-3">
        <div class="flex items-center gap-2 min-w-0">
          <HardDrive class="h-5 w-5 text-[#74c2ff]" />
          <h2 class="truncate font-mono text-[18px]!">{inspected.summary.name}</h2>
        </div>
        <button class="btn btn-normal btn-sm" onclick={() => (inspected = null)}>
          <X class="h-4 w-4" />
        </button>
      </div>

      <div class="flex items-center gap-2">
        <button
          class="pill-tab {modalTab === 'files' ? 'active' : ''}"
          onclick={() => (modalTab = "files")}
        >
          Files
        </button>
        <button
          class="pill-tab {modalTab === 'inspect' ? 'active' : ''}"
          onclick={() => (modalTab = "inspect")}
        >
          Inspect
        </button>
      </div>

      {#if modalTab === "files"}
        <FileBrowser kind="volume" targetId={inspected.summary.name} envId={appStore.envId} />
      {:else}
        <pre class="inset-surface p-4 font-mono text-[12.5px] overflow-auto flex-1 text-slate-800 dark:text-[#b1b8c0]">{JSON.stringify(inspected.raw, null, 2)}</pre>
      {/if}
    </div>
  </div>
{/if}
