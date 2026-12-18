<script lang="ts">
  import { onMount } from "svelte";
  import { slide } from "svelte/transition";
  import { Search, Download, Trash2, Sparkles, Layers, X, RefreshCw, Shield } from "lucide-svelte";
  import {
    api,
    formatBytes,
    type CVEScanSummary,
    type ImageDetail,
    type ImageSummary,
    type ScanReport,
  } from "../lib/api/client";
  import { appStore } from "../lib/stores/app.svelte";
  import OperationTerminal from "../lib/components/OperationTerminal.svelte";
  import CVEFindingModal from "../lib/components/CVEFindingModal.svelte";
  import SplitButton from "../lib/components/SplitButton.svelte";

  let images = $state<ImageSummary[]>([]);
  let scansByDigest = $state<Record<string, CVEScanSummary>>({});
  let selectedReport = $state<ScanReport | null>(null);
  let loading = $state(true);
  let search = $state("");
  let filter = $state<"all" | "used" | "unused" | "dangling">("all");
  let notice = $state("");
  let errorMsg = $state("");

  // Pull image state
  let pullRef = $state("");
  let pulling = $state(false);

  // Inspect modal state
  let inspected = $state<ImageDetail | null>(null);
  let inspectTab = $state<"layers" | "raw">("layers");

  const filtered = $derived(
    images.filter((img) => {
      if (filter === "used" && !img.inUse) return false;
      if (filter === "unused" && img.inUse) return false;
      if (filter === "dangling" && !img.dangling) return false;
      const q = search.trim().toLowerCase();
      if (!q) return true;
      return (
        img.repoTags.some((t) => t.toLowerCase().includes(q)) ||
        img.shortId.toLowerCase().includes(q)
      );
    }),
  );

  const totalSize = $derived(images.reduce((sum, i) => sum + i.size, 0));
  const unusedCount = $derived(images.filter((i) => !i.inUse).length);
  const activeEnvImageOp = $derived(appStore.getImageOp(appStore.envId));

  let loadSeq = 0;

  async function loadImages() {
    const seq = ++loadSeq;
    const targetEnv = appStore.envId;
    loading = true;
    errorMsg = "";
    try {
      const [imgRes, scanRes] = await Promise.all([
        api.listImages(targetEnv),
        api.listCVEScans(targetEnv).catch(() => ({ scans: [], totals: null })),
      ]);
      if (seq !== loadSeq || targetEnv !== appStore.envId) return;
      images = imgRes.images ?? [];
      const map: Record<string, CVEScanSummary> = {};
      for (const sc of scanRes.scans ?? []) {
        map[sc.imageDigest] = sc;
      }
      scansByDigest = map;
    } catch (err) {
      if (seq !== loadSeq || targetEnv !== appStore.envId) return;
      errorMsg = err instanceof Error ? err.message : "Failed to load images";
    } finally {
      if (seq === loadSeq && targetEnv === appStore.envId) {
        loading = false;
      }
    }
  }

  function findScanForImage(img: ImageSummary): CVEScanSummary | null {
    for (const rd of img.digests ?? []) {
      const idx = rd.indexOf("@");
      const sha = idx >= 0 ? rd.slice(idx + 1) : rd;
      if (scansByDigest[sha]) return scansByDigest[sha];
    }
    return scansByDigest[img.id] ?? null;
  }

  async function handleScanImage(e: MouseEvent, img: ImageSummary) {
    e.stopPropagation();
    errorMsg = "";
    const targetEnv = appStore.envId;
    const ref = img.repoTags[0] && img.repoTags[0] !== "<dangling>" ? img.repoTags[0] : img.id;
    try {
      const res = await api.scanImage(ref, targetEnv);
      appStore.setImageOp(res.operationId, `scan · ${ref}`, true, targetEnv);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to start scan";
    }
  }

  async function openScanReport(e: MouseEvent, scan: CVEScanSummary) {
    e.stopPropagation();
    try {
      selectedReport = await api.getCVEScan(scan.imageDigest, appStore.envId);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to load scan report";
    }
  }

  onMount(() => {
    const mountedEnv = appStore.envId;
    void loadImages();
    return () => {
      const op = appStore.getImageOp(mountedEnv);
      if (op && !op.running) {
        appStore.clearImageOp(op.id, mountedEnv);
      }
    };
  });

  async function handlePull(e: SubmitEvent) {
    e.preventDefault();
    if (!pullRef.trim()) return;
    pulling = true;
    errorMsg = "";
    const targetEnv = appStore.envId;
    try {
      const ref = pullRef.trim();
      const res = await api.pullImage(ref, targetEnv);
      pullRef = "";
      appStore.setImageOp(res.operationId, `pull · ${ref}`, true, targetEnv);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Pull failed";
    } finally {
      pulling = false;
    }
  }

  async function handlePrune(all: boolean) {
    const ok = await appStore.confirm({
      title: all ? "Prune all unused images" : "Prune dangling images",
      message: all
        ? "Remove all unused Docker images, not just untagged/dangling ones? They will need to be re-pulled if used again."
        : "Remove all dangling (untagged) Docker images to reclaim disk space?",
      confirmLabel: all ? "Prune All" : "Prune Dangling",
      tone: all ? "danger" : "warning",
    });
    if (!ok) return;
    errorMsg = "";
    notice = "";
    try {
      const res = await api.pruneImages(all, appStore.envId);
      notice = `Pruned ${res.deletedCount} image entries · Reclaimed ${formatBytes(res.spaceReclaimed)}`;
      await loadImages();
      await appStore.refreshAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Prune failed";
    }
  }

  async function handleRemove(e: MouseEvent, img: ImageSummary) {
    e.stopPropagation();
    const label = img.repoTags[0] || img.shortId;
    const ok = await appStore.confirm({
      title: "Delete image",
      message: `Remove image "${label}" from local storage?`,
      confirmLabel: "Delete",
      tone: "danger",
    });
    if (!ok) return;
    errorMsg = "";
    try {
      await api.removeImage(img.id, false, appStore.envId);
      await loadImages();
      await appStore.refreshAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to remove image";
    }
  }

  async function openInspect(img: ImageSummary) {
    inspectTab = "layers";
    try {
      inspected = await api.inspectImage(img.id, appStore.envId);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to inspect image";
    }
  }
</script>

<div class="flex flex-col gap-5">
  <!-- Summary & Pull Bar -->
  <div class="shadow-box big-padding flex flex-wrap items-center justify-between gap-4">
    <form class="flex flex-1 min-w-[260px] max-w-lg items-center gap-2" onsubmit={handlePull}>
      <input
        bind:value={pullRef}
        placeholder="Pull image (e.g. nginx:alpine or ghcr.io/org/app:latest)"
        class="input-field font-mono text-[13.5px]!"
      />
      <button type="submit" class="btn btn-primary" disabled={pulling || !pullRef.trim()}>
        <Download class="h-4 w-4" />
        Pull
      </button>
    </form>

    <div class="flex flex-wrap items-center gap-2">
      <span class="text-[13.5px] text-slate-500 dark:text-[#575c62] mr-2">
        {images.length} images · <span class="font-mono">{formatBytes(totalSize)}</span>
        {#if unusedCount > 0}
          · <span class="text-amber-400">{unusedCount} unused</span>
        {/if}
      </span>
      <SplitButton
        size="sm"
        title="Remove dangling (untagged) images"
        onclick={() => handlePrune(false)}
        items={[
          {
            label: "Prune Dangling",
            description: "Remove untagged/dangling images only",
            onclick: () => handlePrune(false),
          },
          {
            label: "Prune All Unused",
            description: "Remove every image not used by a container",
            tone: "danger",
            onclick: () => handlePrune(true),
          },
        ]}
      >
        <Sparkles class="h-3.5 w-3.5" />
        Prune
      </SplitButton>
      <button class="btn btn-normal btn-sm px-2!" title="Refresh" onclick={loadImages}>
        <RefreshCw class="h-3.5 w-3.5" />
      </button>
    </div>
  </div>

  {#if activeEnvImageOp}
    {@const op = activeEnvImageOp}
    {#key `${op.envId}:${op.id}`}
      <div transition:slide={{ duration: 220 }}>
        <OperationTerminal
          operationId={op.id}
          envId={op.envId}
          label={op.label}
          inline
          autoHideMs={3500}
          onclose={() => appStore.clearImageOp(op.id, op.envId)}
          ondone={() => {
            appStore.markImageOpDone(op.id, op.envId);
            if (op.envId === appStore.envId) {
              void loadImages();
            }
          }}
        />
      </div>
    {/key}
  {/if}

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

  <!-- Filter Bar -->
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="relative w-full max-w-md">
      <Search class="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
      <input bind:value={search} placeholder="Search images..." class="input-field pl-10!" />
    </div>
    <div class="flex items-center gap-1.5">
      {#each ["all", "used", "unused", "dangling"] as const as f}
        <button
          class="pill-tab capitalize {filter === f ? 'active' : ''}"
          onclick={() => (filter = f)}
        >
          {f}
        </button>
      {/each}
    </div>
  </div>

  <!-- Calm 5-column Image Table -->
  <div class="shadow-box big-padding overflow-x-auto">
    {#if loading}
      <div class="py-12 text-center text-slate-500">Loading images...</div>
    {:else if filtered.length === 0}
      <div class="py-12 text-center text-slate-500">No images match this filter.</div>
    {:else}
      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[760px]">
        <div class="grid grid-cols-12 gap-4 px-4 pb-2.5 text-[13px] font-medium text-slate-500 dark:text-[#575c62]">
          <div class="col-span-4">Repository : Tag</div>
          <div class="col-span-2">Status</div>
          <div class="col-span-2">CVEs</div>
          <div class="col-span-2">Size</div>
          <div class="col-span-2 text-right">Actions</div>
        </div>

        {#each filtered as img (img.id)}
          {@const scan = findScanForImage(img)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="calm-row grid grid-cols-12 items-center gap-4 px-4 py-3 cursor-pointer"
            onclick={() => openInspect(img)}
          >
            <div class="col-span-4 min-w-0">
              <div class="truncate font-mono text-[14px] font-medium text-slate-900 dark:text-[#f0f6fc]">
                {img.repoTags[0]}
              </div>
              <div class="text-[12.5px] font-mono text-slate-500 dark:text-[#575c62] truncate">
                {img.shortId}
                {#if img.repoTags.length > 1}
                  · +{img.repoTags.length - 1} tags
                {/if}
                {#if img.containers.length > 0}
                  · used by {img.containers.slice(0, 2).join(", ")}{img.containers.length > 2 ? ` +${img.containers.length - 2}` : ""}
                {/if}
              </div>
            </div>

            <div class="col-span-2">
              {#if img.inUse}
                <span class="inline-flex items-center rounded-full border border-emerald-500/30 bg-emerald-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-emerald-400">
                  In Use ({img.containers.length})
                </span>
              {:else if img.dangling}
                <span class="inline-flex items-center rounded-full border border-amber-500/30 bg-amber-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-amber-400">
                  Dangling
                </span>
              {:else}
                <span class="inline-flex items-center rounded-full border border-slate-500/30 bg-slate-500/15 px-2.5 py-0.5 text-[12.5px] font-medium text-slate-400">
                  Unused
                </span>
              {/if}
            </div>

            <div class="col-span-2">
              {#if scan}
                <button
                  class="inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[12px] font-mono font-medium cursor-pointer {scan.criticalCount > 0
                    ? 'border-rose-500/40 bg-rose-500/15 text-rose-400'
                    : scan.highCount > 0
                      ? 'border-amber-500/35 bg-amber-500/10 text-amber-400'
                      : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'}"
                  title="Click to inspect CVE findings"
                  onclick={(e) => openScanReport(e, scan)}
                >
                  {scan.criticalCount}C · {scan.highCount}H
                </button>
              {:else}
                <span class="text-[12.5px] text-slate-400 dark:text-[#575c62]">—</span>
              {/if}
            </div>

            <div class="col-span-2 font-mono text-[13.5px] text-slate-700 dark:text-[#b1b8c0]">
              {formatBytes(img.size)}
            </div>

            <div class="col-span-2 flex items-center justify-end gap-1.5">
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Scan image for CVEs"
                disabled={img.dangling || Boolean(activeEnvImageOp?.running)}
                onclick={(e) => handleScanImage(e, img)}
              >
                <Shield class="h-3.5 w-3.5 text-[#74c2ff]" />
              </button>
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Remove image"
                disabled={img.inUse}
                onclick={(e) => handleRemove(e, img)}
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

<!-- Image Layer Inspector Modal -->
{#if inspected}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (inspected = null)}
  >
    <div
      class="shadow-box big-padding w-full max-w-4xl max-h-[88vh] flex flex-col gap-4"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <Layers class="h-5 w-5 text-[#74c2ff]" />
            <h2 class="truncate font-mono text-[18px]!">{inspected.summary.repoTags[0]}</h2>
          </div>
          <div class="mt-0.5 font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]">
            {inspected.summary.id} · {formatBytes(inspected.summary.size)} · {inspected.layers.length} layers
          </div>
        </div>
        <button class="btn btn-normal btn-sm" onclick={() => (inspected = null)}>
          <X class="h-4 w-4" />
        </button>
      </div>

      <div class="flex items-center gap-2">
        <button
          class="pill-tab {inspectTab === 'layers' ? 'active' : ''}"
          onclick={() => (inspectTab = "layers")}
        >
          Layers ({inspected.layers.length})
        </button>
        <button
          class="pill-tab {inspectTab === 'raw' ? 'active' : ''}"
          onclick={() => (inspectTab = "raw")}
        >
          Raw Inspect
        </button>
      </div>

      <div class="flex-1 overflow-y-auto">
        {#if inspectTab === "layers"}
          <div class="flex flex-col gap-2">
            {#each inspected.layers as layer, idx (idx)}
              <div class="inset-surface p-3 flex items-start justify-between gap-4 text-[13px]">
                <div class="min-w-0 font-mono text-slate-800 dark:text-[#b1b8c0] break-all">
                  {layer.createdBy || "<missing>"}
                </div>
                <span class="font-mono text-[12.5px] text-[#74c2ff] shrink-0">
                  {formatBytes(layer.size)}
                </span>
              </div>
            {/each}
          </div>
        {:else}
          <pre class="inset-surface p-4 font-mono text-[12.5px] overflow-auto text-slate-800 dark:text-[#b1b8c0]">{JSON.stringify(inspected.raw, null, 2)}</pre>
        {/if}
      </div>
    </div>
  </div>
{/if}

<CVEFindingModal
  report={selectedReport}
  envId={appStore.envId}
  onclose={() => (selectedReport = null)}
/>
