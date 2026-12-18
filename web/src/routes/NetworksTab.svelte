<script lang="ts">
  import { onMount } from "svelte";
  import { Search, Plus, Trash2, Sparkles, Network, Link2, Unlink, X, RefreshCw } from "lucide-svelte";
  import { api, type NetworkDetail, type NetworkSummary } from "../lib/api/client";
  import { appStore } from "../lib/stores/app.svelte";

  let networks = $state<NetworkSummary[]>([]);
  let loading = $state(true);
  let search = $state("");
  let notice = $state("");
  let errorMsg = $state("");

  // Create network modal
  let createOpen = $state(false);
  let newName = $state("");
  let newDriver = $state("bridge");
  let newSubnet = $state("");
  let newGateway = $state("");
  let newInternal = $state(false);
  let newAttachable = $state(true);
  let creating = $state(false);

  // Manage / inspect modal
  let inspected = $state<NetworkDetail | null>(null);
  let connectContainerId = $state("");
  let managing = $state(false);

  const filtered = $derived(
    networks.filter((n) => {
      const q = search.trim().toLowerCase();
      if (!q) return true;
      return (
        n.name.toLowerCase().includes(q) ||
        n.driver.toLowerCase().includes(q) ||
        (n.subnet ?? "").toLowerCase().includes(q)
      );
    }),
  );

  // Running containers not yet connected to the currently inspected network
  const connectableContainers = $derived.by(() => {
    if (!inspected) return [];
    const attachedIds = new Set(inspected.summary.containers.map((c) => c.id));
    return appStore.containers.filter((c) => c.state === "running" && !attachedIds.has(c.id));
  });

  async function loadNetworks() {
    loading = true;
    errorMsg = "";
    try {
      const res = await api.listNetworks(appStore.envId);
      networks = res.networks ?? [];
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to load networks";
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    void loadNetworks();
  });

  async function handleCreate(e: SubmitEvent) {
    e.preventDefault();
    creating = true;
    errorMsg = "";
    try {
      await api.createNetwork(
        {
          name: newName.trim(),
          driver: newDriver,
          subnet: newSubnet.trim() || undefined,
          gateway: newGateway.trim() || undefined,
          internal: newInternal,
          attachable: newAttachable,
        },
        appStore.envId,
      );
      createOpen = false;
      newName = "";
      newSubnet = "";
      newGateway = "";
      await loadNetworks();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to create network";
    } finally {
      creating = false;
    }
  }

  async function handleRemove(e: MouseEvent, n: NetworkSummary) {
    e.stopPropagation();
    const ok = await appStore.confirm({
      title: "Delete network",
      message: `Delete Docker network "${n.name}"?`,
      confirmLabel: "Delete Network",
      tone: "danger",
    });
    if (!ok) return;
    errorMsg = "";
    try {
      await api.removeNetwork(n.id, appStore.envId);
      await loadNetworks();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to remove network";
    }
  }

  async function handlePrune() {
    const ok = await appStore.confirm({
      title: "Prune unused networks",
      message: "Remove all unused user-defined Docker networks?",
      confirmLabel: "Prune Networks",
      tone: "warning",
    });
    if (!ok) return;
    errorMsg = "";
    notice = "";
    try {
      const res = await api.pruneNetworks(appStore.envId);
      notice = `Pruned ${res.deletedCount} unused networks`;
      await loadNetworks();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Prune failed";
    }
  }

  async function openInspect(n: NetworkSummary) {
    connectContainerId = "";
    try {
      inspected = await api.inspectNetwork(n.id, appStore.envId);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to inspect network";
    }
  }

  async function handleConnect() {
    if (!inspected || !connectContainerId) return;
    managing = true;
    errorMsg = "";
    try {
      await api.connectNetwork(inspected.summary.id, connectContainerId, appStore.envId);
      connectContainerId = "";
      inspected = await api.inspectNetwork(inspected.summary.id, appStore.envId);
      await loadNetworks();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to connect container";
    } finally {
      managing = false;
    }
  }

  async function handleDisconnect(containerId: string) {
    if (!inspected) return;
    managing = true;
    errorMsg = "";
    try {
      await api.disconnectNetwork(inspected.summary.id, containerId, false, appStore.envId);
      inspected = await api.inspectNetwork(inspected.summary.id, appStore.envId);
      await loadNetworks();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to disconnect container";
    } finally {
      managing = false;
    }
  }
</script>

<div class="flex flex-col gap-5">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="relative w-full max-w-md">
      <Search class="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
      <input bind:value={search} placeholder="Search networks or subnets..." class="input-field pl-10!" />
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <button class="btn btn-normal btn-sm" onclick={handlePrune}>
        <Sparkles class="h-3.5 w-3.5" />
        Prune Unused
      </button>
      <button class="btn btn-primary btn-sm" onclick={() => (createOpen = true)}>
        <Plus class="h-3.5 w-3.5" />
        New Network
      </button>
      <button class="btn btn-normal btn-sm px-2!" title="Refresh" onclick={loadNetworks}>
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
      <div class="py-12 text-center text-slate-500">Loading networks...</div>
    {:else if filtered.length === 0}
      <div class="py-12 text-center text-slate-500">No networks found.</div>
    {:else}
      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[740px]">
        <div class="grid grid-cols-12 gap-4 px-4 pb-2.5 text-[13px] font-medium text-slate-500 dark:text-[#575c62]">
          <div class="col-span-3">Name</div>
          <div class="col-span-2">Driver / Scope</div>
          <div class="col-span-3">Subnet / Gateway</div>
          <div class="col-span-3">Attached Containers</div>
          <div class="col-span-1 text-right">Actions</div>
        </div>

        {#each filtered as n (n.id)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="calm-row grid grid-cols-12 items-center gap-4 px-4 py-3 cursor-pointer"
            onclick={() => openInspect(n)}
          >
            <div class="col-span-3 min-w-0">
              <div class="flex items-center gap-2">
                <span class="truncate text-[14.5px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                  {n.name}
                </span>
                {#if n.builtIn}
                  <span class="rounded bg-slate-200 dark:bg-[#161b22] px-1.5 py-0.5 text-[11px] text-slate-500">
                    built-in
                  </span>
                {/if}
              </div>
              <div class="font-mono text-[12px] text-slate-500 dark:text-[#575c62]">{n.shortId}</div>
            </div>

            <div class="col-span-2 font-mono text-[13px] text-slate-700 dark:text-[#b1b8c0]">
              {n.driver} · {n.scope}
            </div>

            <div class="col-span-3 font-mono text-[12.5px] text-slate-500 dark:text-[#b1b8c0]">
              {#if n.subnet}
                <div>{n.subnet}</div>
                {#if n.gateway}
                  <div class="text-slate-400 dark:text-[#575c62]">gw {n.gateway}</div>
                {/if}
              {:else}
                <span class="text-slate-400 dark:text-[#575c62]">—</span>
              {/if}
            </div>

            <div class="col-span-3">
              {#if n.containers.length > 0}
                <span class="inline-flex items-center rounded-full border border-[#74c2ff]/30 bg-[#74c2ff]/10 px-2.5 py-0.5 text-[12.5px] font-medium text-[#74c2ff]">
                  {n.containers.length} attached
                </span>
              {:else}
                <span class="text-[13px] text-slate-400 dark:text-[#575c62]">None</span>
              {/if}
            </div>

            <div class="col-span-1 flex justify-end">
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Remove network"
                disabled={n.builtIn || n.containers.length > 0}
                onclick={(e) => handleRemove(e, n)}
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

<!-- Create Network Modal -->
{#if createOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (createOpen = false)}
  >
    <div class="shadow-box big-padding w-full max-w-md" onclick={(e) => e.stopPropagation()}>
      <div class="flex items-center justify-between mb-4">
        <h2>Create Network</h2>
        <button class="btn btn-normal btn-sm" onclick={() => (createOpen = false)}>
          <X class="h-4 w-4" />
        </button>
      </div>
      <form class="flex flex-col gap-4" onsubmit={handleCreate}>
        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="net-name">Name</label>
          <input id="net-name" class="input-field font-mono" bind:value={newName} placeholder="proxy_net" required />
        </div>
        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="net-driver">Driver</label>
          <select id="net-driver" class="input-field" bind:value={newDriver}>
            <option value="bridge">bridge</option>
            <option value="macvlan">macvlan</option>
            <option value="ipvlan">ipvlan</option>
            <option value="overlay">overlay</option>
          </select>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="block text-[13.5px] font-medium mb-1" for="net-subnet">Subnet (optional)</label>
            <input id="net-subnet" class="input-field font-mono text-[13px]!" bind:value={newSubnet} placeholder="172.28.0.0/16" />
          </div>
          <div>
            <label class="block text-[13.5px] font-medium mb-1" for="net-gw">Gateway (optional)</label>
            <input id="net-gw" class="input-field font-mono text-[13px]!" bind:value={newGateway} placeholder="172.28.0.1" />
          </div>
        </div>
        <div class="flex items-center gap-5 text-[14px]">
          <label class="flex items-center gap-2 cursor-pointer">
            <input type="checkbox" bind:checked={newAttachable} /> Attachable
          </label>
          <label class="flex items-center gap-2 cursor-pointer">
            <input type="checkbox" bind:checked={newInternal} /> Internal only
          </label>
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

<!-- Network Manage & Inspect Modal -->
{#if inspected}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (inspected = null)}
  >
    <div
      class="shadow-box big-padding w-full max-w-3xl max-h-[88vh] flex flex-col gap-5 overflow-y-auto"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-2.5">
          <Network class="h-5 w-5 text-[#74c2ff]" />
          <h2>{inspected.summary.name}</h2>
          <span class="font-mono text-[13px] text-slate-500">
            {inspected.summary.driver} · {inspected.summary.subnet || "auto"}
          </span>
        </div>
        <button class="btn btn-normal btn-sm" onclick={() => (inspected = null)}>
          <X class="h-4 w-4" />
        </button>
      </div>

      <!-- Attach Running Container -->
      {#if !inspected.summary.builtIn || inspected.summary.name === "bridge"}
        <div class="inset-surface p-4 flex flex-wrap items-center gap-3">
          <span class="text-[13.5px] font-medium text-slate-700 dark:text-[#f0f6fc]">
            Attach running container:
          </span>
          <select class="input-field flex-1 min-w-[200px] py-1.5!" bind:value={connectContainerId}>
            <option value="">Select a container...</option>
            {#each connectableContainers as c (c.id)}
              <option value={c.id}>{c.name}</option>
            {/each}
          </select>
          <button
            class="btn btn-primary btn-sm"
            disabled={!connectContainerId || managing}
            onclick={handleConnect}
          >
            <Link2 class="h-3.5 w-3.5" />
            Connect
          </button>
        </div>
      {/if}

      <!-- Attached Containers List -->
      <div>
        <div class="text-[13px] font-semibold uppercase tracking-wider text-slate-400 dark:text-[#575c62] mb-2">
          Attached Containers ({inspected.summary.containers.length})
        </div>
        {#if inspected.summary.containers.length === 0}
          <p class="text-[14px] text-slate-500 py-4">No containers currently connected.</p>
        {:else}
          <div class="flex flex-col gap-2">
            {#each inspected.summary.containers as c (c.id)}
              <div class="inset-surface px-3.5 py-2.5 flex items-center justify-between gap-3">
                <div>
                  <div class="font-medium text-[14.5px] text-slate-900 dark:text-[#f0f6fc]">{c.name}</div>
                  <div class="font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]">
                    {c.ipv4Address || "no IPv4"} {c.macAddress ? `· ${c.macAddress}` : ""}
                  </div>
                </div>
                <button
                  class="btn btn-normal btn-sm"
                  disabled={managing}
                  onclick={() => handleDisconnect(c.id)}
                >
                  <Unlink class="h-3.5 w-3.5 text-rose-400" />
                  Disconnect
                </button>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
