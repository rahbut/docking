<script lang="ts">
  import {
    Layers,
    ArrowUpCircle,
    LayoutGrid,
    List,
    RefreshCw,
    Plus,
    Box,
    Server,
    AlertTriangle,
    ArrowRight,
    Loader2,
  } from "lucide-svelte";
  import {
    api,
    formatBytes,
    formatImageRef,
    type FleetHostOverview,
  } from "../lib/api/client";
  import { appStore, extractLinksFromContainer } from "../lib/stores/app.svelte";
  import StatusPill from "../lib/components/StatusPill.svelte";
  import Sparkline from "../lib/components/Sparkline.svelte";
  import PortPills from "../lib/components/PortPills.svelte";

  let stackFilter = $state<"all" | "running" | "updates">("all");
  let checkingAll = $state(false);

  const visibleStacks = $derived(
    appStore.stacks.filter((s) => {
      if (stackFilter === "running") return s.status === "running" || s.status === "partial";
      if (stackFilter === "updates") {
        return s.updateAvailable === true || appStore.hasStaleContainer(s.name);
      }
      return true;
    }),
  );

  function filterFleetStacks(host: FleetHostOverview) {
    return (host.stacks ?? []).filter((s) => {
      if (stackFilter === "running") return s.status === "running" || s.status === "partial";
      if (stackFilter === "updates") {
        return s.updateAvailable === true || appStore.hasFleetStaleContainer(host, s.name);
      }
      return true;
    });
  }

  const fleetHosts = $derived(appStore.fleet?.hosts ?? []);
  const fleetTotals = $derived(appStore.fleet?.totals ?? null);
  const fleetStandalone = $derived(
    fleetHosts.flatMap((h) =>
      (h.containers ?? [])
        .filter((c) => !c.stack)
        .map((c) => ({ envId: h.environment.id, hostName: appStore.envDisplayName(h.environment.id), container: c })),
    ),
  );
  const fleetAttentionCount = $derived(
    (fleetTotals?.updatesAvailable ?? 0) + (fleetTotals?.staleStacks ?? 0),
  );

  async function checkAllUpdates() {
    checkingAll = true;
    try {
      if (appStore.isAllHosts) {
        await api.fleetCheckAllUpdates();
        await appStore.refreshFleet();
      } else {
        await api.checkAllStackUpdates(appStore.envId);
        await appStore.refreshAll();
      }
    } finally {
      checkingAll = false;
    }
  }
</script>

{#if appStore.isAllHosts}
  <!-- ═══════════════════════════════════════════════════════════════════════════
       ALL-HOSTS FLEET OVERVIEW
       ═══════════════════════════════════════════════════════════════════════════ -->
  <div class="flex flex-col gap-7">
    <!-- Header -->
    <div class="flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1>Overview</h1>
        <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
          <span class="font-medium text-slate-700 dark:text-[#b1b8c0]">All Hosts</span>
          {#if fleetTotals}
            · {fleetTotals.hostsOnline}/{fleetTotals.hostsTotal} online
            · {fleetTotals.stacksRunning} running stacks
          {/if}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <button
          class="btn btn-normal"
          onclick={checkAllUpdates}
          disabled={checkingAll}
        >
          <RefreshCw class="h-4 w-4 {checkingAll ? 'animate-spin' : ''}" />
          {checkingAll ? "Checking All..." : "Check Updates"}
        </button>
        <button
          class="btn btn-primary"
          onclick={() => (appStore.createStackOpen = true)}
        >
          <Plus class="h-4 w-4" />
          New Stack
        </button>
      </div>
    </div>

    <!-- Fleet KPI Strip -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <!-- Hosts Online -->
      <div class="shadow-box big-padding flex flex-col justify-between gap-2.5">
        <div class="flex items-center justify-between">
          <span class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
            Fleet Hosts
          </span>
          <span class="font-mono text-[12px] text-emerald-400">
            {appStore.fleetLoading || appStore.anyEnvProbing ? "SYNC" : "LIVE"}
          </span>
        </div>
        <div class="flex items-baseline gap-2">
          <span class="text-[30px] font-semibold tabular-nums text-slate-900 dark:text-[#f0f6fc]">
            {fleetTotals?.hostsOnline ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">
            / {fleetTotals?.hostsTotal ?? appStore.environments.length} online
          </span>
        </div>
        <div class="flex flex-wrap gap-1.5 pt-1">
          {#each fleetHosts as h (h.environment.id)}
            {@const hostRestarting = appStore.isEnvRestarting(h.environment.id)}
            {@const hostProbing = appStore.isEnvProbing(h.environment.id)}
            <button
              class="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 dark:border-[#1d2634] bg-slate-50 dark:bg-[#070a10] px-2 py-0.5 text-[12px] text-slate-600 dark:text-[#b1b8c0] hover:border-[#74c2ff]/60 cursor-pointer transition"
              onclick={() => void appStore.selectEnvironment(h.environment.id)}
              title={hostRestarting
                ? "Restarting Docking agent…"
                : hostProbing
                  ? "Checking host connectivity…"
                  : h.environment.connected
                    ? `Focus ${appStore.envDisplayName(h.environment.id)}`
                    : h.environment.error || "Host offline"}
            >
              {#if hostRestarting || hostProbing}
                <Loader2 class="h-3 w-3 animate-spin text-[#74c2ff] shrink-0" />
              {:else}
                <span
                  class="h-1.5 w-1.5 rounded-full {h.environment.connected
                    ? 'bg-emerald-400'
                    : 'bg-rose-400'}"
                ></span>
              {/if}
              <span class="truncate max-w-[110px]">{appStore.envDisplayName(h.environment.id)}</span>
            </button>
          {/each}
        </div>
      </div>

      <!-- Active Stacks -->
      <div class="shadow-box big-padding flex flex-col justify-between">
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Active Stacks
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span class="text-[30px] font-semibold tabular-nums text-slate-900 dark:text-[#f0f6fc]">
            {fleetTotals?.stacksRunning ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">
            / {fleetTotals?.stacksTotal ?? 0} total
          </span>
        </div>
        <div class="mt-1 text-[13px] text-slate-500 dark:text-[#575c62]">
          {fleetTotals?.stacksExited ?? 0} stopped across fleet
        </div>
      </div>

      <!-- Containers -->
      <button
        class="shadow-box big-padding flex flex-col justify-between text-left transition hover:border-[#86e6a9]/50 cursor-pointer"
        onclick={() => appStore.navigate({ page: "system", tab: "containers" })}
      >
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Containers
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span class="text-[30px] font-semibold tabular-nums text-emerald-400">
            {fleetTotals?.containersRunning ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">
            / {fleetTotals?.containersTotal ?? 0} running
          </span>
        </div>
        <div class="mt-1 text-[13px] {(fleetTotals?.containersUnhealthy ?? 0) > 0 ? 'text-rose-400' : 'text-slate-500 dark:text-[#575c62]'}">
          {#if (fleetTotals?.containersUnhealthy ?? 0) > 0}
            {fleetTotals?.containersUnhealthy} unhealthy
          {:else}
            {fleetTotals?.containersStopped ?? 0} stopped
          {/if}
        </div>
      </button>

      <!-- Updates & Attention -->
      <button
        class="shadow-box big-padding flex flex-col justify-between text-left transition hover:border-[#f8a306]/50 cursor-pointer"
        onclick={() => (stackFilter = stackFilter === "updates" ? "all" : "updates")}
      >
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Updates Available
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span
            class="text-[30px] font-semibold tabular-nums {fleetAttentionCount > 0
              ? 'text-[#f8a306]'
              : 'text-slate-900 dark:text-[#f0f6fc]'}"
          >
            {fleetAttentionCount}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">stacks</span>
        </div>
        <div class="mt-1 text-[13px] text-slate-500 dark:text-[#575c62]">
          {fleetAttentionCount > 0
            ? "Click to filter updates & stale"
            : "All checked images up to date"}
        </div>
      </button>
    </div>

    <!-- Filter bar + Cards/List toggle -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-3">
        <h2>Stacks by Host</h2>
        <div class="flex items-center gap-1">
          <button
            class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'all' ? 'active' : ''}"
            onclick={() => (stackFilter = "all")}
          >
            All ({fleetTotals?.stacksTotal ?? 0})
          </button>
          <button
            class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'running' ? 'active' : ''}"
            onclick={() => (stackFilter = "running")}
          >
            Running
          </button>
          <button
            class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'updates' ? 'active' : ''}"
            onclick={() => (stackFilter = "updates")}
          >
            Updates
          </button>
        </div>
      </div>

      <div class="flex items-center rounded-xl border border-slate-200 dark:border-[#1d2634] bg-white dark:bg-[#0d1117] p-0.5">
        <button
          class="rounded-lg p-1.5 transition cursor-pointer {appStore.stackViewMode === 'cards'
            ? 'bg-slate-100 dark:bg-[#161b22] text-[#74c2ff]'
            : 'text-slate-400 hover:text-slate-600'}"
          title="Card grid"
          onclick={() => appStore.setStackViewMode("cards")}
        >
          <LayoutGrid class="h-4 w-4" />
        </button>
        <button
          class="rounded-lg p-1.5 transition cursor-pointer {appStore.stackViewMode === 'list'
            ? 'bg-slate-100 dark:bg-[#161b22] text-[#74c2ff]'
            : 'text-slate-400 hover:text-slate-600'}"
          title="Compact list"
          onclick={() => appStore.setStackViewMode("list")}
        >
          <List class="h-4 w-4" />
        </button>
      </div>
    </div>

    <!-- Per-Host Stack Sections -->
    <div class="flex flex-col gap-7">
      {#each fleetHosts as host (host.environment.id)}
        {@const env = host.environment}
        {@const hostStacks = filterFleetStacks(host)}
        {@const hostCpu = appStore.getFleetHostCpuPct(host)}
        {@const hostMem = appStore.getFleetHostMemUsage(host)}
        {@const hostRestart = appStore.getEnvRestart(env.id)}
        {@const hostRestarting = appStore.isEnvRestarting(env.id)}
        {@const hostProbing = appStore.isEnvProbing(env.id)}
        <section class="flex flex-col gap-3.5">
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200/80 dark:border-[#1d2634] pb-2.5">
            <div class="flex flex-wrap items-center gap-2.5">
              {#if hostRestarting || hostProbing}
                <Loader2 class="h-3.5 w-3.5 animate-spin text-[#74c2ff] shrink-0" />
              {:else}
                <span
                  class="h-2.5 w-2.5 rounded-full {env.connected ? 'bg-emerald-400' : 'bg-rose-400'}"
                ></span>
              {/if}
              <h3 class="text-[17px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                {appStore.envDisplayName(env.id)}
              </h3>
              {#if env.kind === "local"}
                <span class="rounded-md bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] text-slate-500">
                  local
                </span>
              {/if}
              {#if hostRestarting}
                <span class="rounded-full border border-[#74c2ff]/35 bg-[#74c2ff]/10 px-2.5 py-0.5 text-[12px] font-medium text-[#74c2ff]">
                  {hostRestart?.phase === "updating" ? "Updating agent…" : "Restarting agent…"}
                </span>
              {:else if hostProbing}
                <span class="text-[13px] text-slate-500 dark:text-[#575c62]">
                  Checking…
                </span>
              {:else if env.connected && host.overview?.host}
                <span class="text-[13px] text-slate-500 dark:text-[#575c62] font-mono">
                  CPU {hostCpu.toFixed(1)}% · RAM {formatBytes(hostMem)} / {formatBytes(host.overview.host.memoryBytes)}
                  {#if host.overview.host.diskTotalBytes}
                    · Disk {(host.overview.host.diskUsedPct ?? 0).toFixed(0)}%
                  {/if}
                </span>
              {/if}
            </div>

            <button
              class="inline-flex items-center gap-1 text-[13px] text-slate-500 hover:text-[#74c2ff] transition cursor-pointer"
              onclick={() => void appStore.selectEnvironment(env.id)}
            >
              <span>Focus host</span>
              <ArrowRight class="h-3.5 w-3.5" />
            </button>
          </div>

          {#if hostProbing && !hostRestarting}
            <div class="rounded-2xl border border-dashed border-slate-200 dark:border-[#1d2634] px-4 py-5 flex items-center gap-2.5 text-[13.5px] text-slate-500 dark:text-[#575c62]">
              <Loader2 class="h-4 w-4 animate-spin text-[#74c2ff] shrink-0" />
              <span>Checking host connectivity…</span>
            </div>
          {:else if !env.connected && !hostRestarting}
            <div class="rounded-2xl border border-rose-500/30 bg-rose-500/8 px-4 py-3.5 flex flex-wrap items-center justify-between gap-3">
              <div class="flex items-center gap-2.5 text-[14px] text-rose-400">
                <AlertTriangle class="h-4 w-4 shrink-0" />
                <span>
                  Unable to reach <strong>{appStore.envDisplayName(env.id)}</strong>
                  {#if env.error}
                    — {env.error}
                  {/if}
                </span>
              </div>
              <button
                class="btn btn-normal btn-sm"
                onclick={() => appStore.navigate({ page: "settings" })}
              >
                Manage Hosts
              </button>
            </div>
          {:else if hostStacks.length === 0}
            <div class="rounded-2xl border border-dashed border-slate-200 dark:border-[#1d2634] px-4 py-6 text-center text-[13.5px] text-slate-500 dark:text-[#575c62]">
              {stackFilter === "all" ? "No stacks on this host yet." : "No stacks match this filter on this host."}
            </div>
          {:else if appStore.stackViewMode === "cards"}
            <div class="grid grid-cols-1 gap-4 lg:grid-cols-2 2xl:grid-cols-3">
              {#each hostStacks as stack (env.id + ":" + stack.name)}
                {@const m = appStore.getFleetStackMetrics(host, stack.name)}
                {@const stale = appStore.hasFleetStaleContainer(host, stack.name)}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div
                  class="shadow-box big-padding flex flex-col justify-between gap-4 transition hover:border-[#74c2ff]/45 cursor-pointer group"
                  onclick={() =>
                    appStore.navigate({ page: "stack-detail", envId: env.id, name: stack.name })}
                >
                  <div class="flex items-start justify-between gap-3">
                    <div class="min-w-0">
                      <div class="flex items-center gap-2">
                        <span
                          class="truncate text-[17px] font-semibold text-slate-900 dark:text-[#f0f6fc] group-hover:text-[#74c2ff] transition"
                        >
                          {stack.name}
                        </span>
                        {#if !stack.isManaged}
                          <span
                            class="rounded bg-slate-200 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] text-slate-500"
                          >
                            No compose file
                          </span>
                        {/if}
                      </div>
                      <div class="mt-0.5 text-[13px] text-slate-500 dark:text-[#575c62]">
                        {m.runningCount}/{m.totalCount} containers running
                      </div>
                    </div>

                    <div class="flex items-center gap-2 shrink-0">
                      {#if stack.updateAvailable || stale}
                        <span
                          class="badge-update inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[12px] font-medium"
                          title={stale
                            ? "Container is still running an older untagged image — recreate stack to apply"
                            : "Newer image digest available"}
                        >
                          <ArrowUpCircle class="h-3.5 w-3.5" />
                          {stale && !stack.updateAvailable ? "Recreate" : "Update"}
                        </span>
                      {/if}
                      <StatusPill status={stack.status} />
                    </div>
                  </div>

                  {#if m.links.length > 0}
                    <PortPills links={m.links} maxVisible={4} />
                  {/if}

                  <div class="border-t border-slate-100 dark:border-[#1d2634]/70 pt-3.5">
                    {#if m.runningCount > 0}
                      <div class="mx-auto grid w-full max-w-[270px] grid-cols-2 gap-5">
                        <Sparkline
                          label="CPU"
                          valueText="{m.cpuPct.toFixed(1)}%"
                          points={m.cpuHistory}
                          minCeiling={5}
                          formatPoint={(v) => `${v.toFixed(1)}%`}
                          compact
                        />
                        <Sparkline
                          label="RAM"
                          valueText={formatBytes(m.memUsage)}
                          points={m.memBytesHistory}
                          minCeiling={1024 * 1024}
                          formatPoint={formatBytes}
                          accent="mint"
                          compact
                        />
                      </div>
                    {:else}
                      <span class="text-[13px] text-slate-400 dark:text-[#575c62]">
                        Idle · no running containers
                      </span>
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          {:else}
            <div class="shadow-box big-padding overflow-x-auto">
              <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[760px]">
                {#each hostStacks as stack (env.id + ":" + stack.name)}
                  {@const m = appStore.getFleetStackMetrics(host, stack.name)}
                  {@const stale = appStore.hasFleetStaleContainer(host, stack.name)}
                  <!-- svelte-ignore a11y_click_events_have_key_events -->
                  <!-- svelte-ignore a11y_no_static_element_interactions -->
                  <div
                    class="calm-row grid grid-cols-12 items-center gap-4 px-3 py-3 cursor-pointer"
                    onclick={() =>
                      appStore.navigate({ page: "stack-detail", envId: env.id, name: stack.name })}
                  >
                    <div class="col-span-3 min-w-0">
                      <div class="flex items-center gap-2">
                        <span class="truncate text-[15.5px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                          {stack.name}
                        </span>
                        {#if stack.updateAvailable || stale}
                          <span class="badge-update rounded-full px-2 py-0.5 text-[11.5px]">
                            {stale && !stack.updateAvailable ? "Recreate" : "Update"}
                          </span>
                        {/if}
                      </div>
                      <div class="text-[13px] text-slate-500 dark:text-[#575c62]">
                        {m.runningCount}/{m.totalCount} running
                      </div>
                    </div>

                    <div class="col-span-2">
                      <StatusPill status={stack.status} />
                    </div>

                    <div class="col-span-3">
                      <PortPills links={m.links} maxVisible={3} />
                    </div>

                    <div class="col-span-4 flex justify-center">
                      {#if m.runningCount > 0}
                        <div class="grid w-full max-w-[270px] grid-cols-2 gap-5">
                          <Sparkline
                            label="CPU"
                            valueText="{m.cpuPct.toFixed(1)}%"
                            points={m.cpuHistory}
                            minCeiling={5}
                            formatPoint={(v) => `${v.toFixed(1)}%`}
                            compact
                          />
                          <Sparkline
                            label="RAM"
                            valueText={formatBytes(m.memUsage)}
                            points={m.memBytesHistory}
                            minCeiling={1024 * 1024}
                            formatPoint={formatBytes}
                            accent="mint"
                            compact
                          />
                        </div>
                      {:else}
                        <span class="text-[13px] text-slate-400 dark:text-[#575c62]">—</span>
                      {/if}
                    </div>
                  </div>
                {/each}
              </div>
            </div>
          {/if}
        </section>
      {/each}
    </div>

    <!-- Standalone Containers across fleet -->
    {#if fleetStandalone.length > 0}
      <section class="flex flex-col gap-3">
        <div class="flex items-center gap-2">
          <Box class="h-4 w-4 text-[#86e6a9]" />
          <h2>Standalone Containers</h2>
          <span class="text-[13px] text-slate-500 dark:text-[#575c62]">
            ({fleetStandalone.length})
          </span>
        </div>

        <div class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {#each fleetStandalone as item (item.envId + ":" + item.container.id)}
            {@const c = item.container}
            {@const links = extractLinksFromContainer(c, appStore.publicHostFor(item.envId))}
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              class="shadow-box big-padding flex flex-col gap-3 transition hover:border-[#86e6a9]/45 cursor-pointer"
              onclick={() =>
                appStore.navigate({ page: "container-detail", envId: item.envId, id: c.id })}
            >
              <div class="flex items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="truncate text-[15px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                      {c.name}
                    </span>
                    <span class="rounded bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.5 text-[11px] font-mono text-slate-500 shrink-0">
                      {item.hostName}
                    </span>
                  </div>
                  <div class="truncate font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]" title={c.image}>
                    {formatImageRef(c.image)}
                  </div>
                </div>
                <StatusPill status={c.state} health={c.health} />
              </div>

              {#if links.length > 0}
                <PortPills {links} maxVisible={3} />
              {/if}
            </div>
          {/each}
        </div>
      </section>
    {/if}
  </div>
{:else}
  <!-- ═══════════════════════════════════════════════════════════════════════════
       SINGLE-HOST OVERVIEW
       ═══════════════════════════════════════════════════════════════════════════ -->
  <div class="flex flex-col gap-7">
    <!-- Header -->
    <div class="flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1>Overview</h1>
        <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
          {#if appStore.overview?.host.connected}
            <span class="font-medium text-slate-700 dark:text-[#b1b8c0]">
              {appStore.envDisplayName(appStore.envId)}
            </span>
            · Docker v{appStore.overview.host.dockerVersion}
            · {appStore.overview.host.cpus} vCPU · {formatBytes(appStore.overview.host.memoryBytes)}
          {:else}
            {appStore.envDisplayName(appStore.envId)}
          {/if}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <button
          class="btn btn-normal"
          onclick={checkAllUpdates}
          disabled={checkingAll}
        >
          <RefreshCw class="h-4 w-4 {checkingAll ? 'animate-spin' : ''}" />
          {checkingAll ? "Checking..." : "Check Updates"}
        </button>
        <button
          class="btn btn-primary"
          onclick={() => (appStore.createStackOpen = true)}
        >
          <Plus class="h-4 w-4" />
          New Stack
        </button>
      </div>
    </div>

    <!-- Dashboard KPI + Live System Usage Strip -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <!-- Overall System Usage (Live CPU & RAM Sparklines) -->
      <div class="shadow-box big-padding flex flex-col justify-between gap-3">
        <div class="flex items-center justify-between">
          <span class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
            System Usage
          </span>
          <span class="font-mono text-[12px] text-emerald-400">
            {appStore.sseConnected ? "LIVE · 2m" : "SYNC"}
          </span>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <Sparkline
            label="CPU"
            valueText="{appStore.hostTotalCpuPct.toFixed(1)}%"
            points={appStore.hostCpuHistory}
            autoScale={false}
            max={100}
            formatPoint={(v) => `${v.toFixed(1)}%`}
            accent="sky"
          />
          <Sparkline
            label="RAM"
            valueText={formatBytes(appStore.hostTotalMemUsage)}
            points={appStore.hostMemHistory}
            autoScale={false}
            max={100}
            formatPoint={(v) => `${v.toFixed(1)}%`}
            accent="mint"
          />
        </div>
        {#if appStore.overview?.host.diskTotalBytes}
          {@const dpct = Math.min(100, appStore.overview.host.diskUsedPct ?? 0)}
          <div class="pt-1 border-t border-slate-100 dark:border-[#1d2634]/70">
            <div class="flex items-center justify-between text-[12px] mb-1">
              <span class="text-slate-500 dark:text-[#575c62]">
                Disk ({appStore.overview.host.diskPath || "/"})
              </span>
              <span class="font-mono text-slate-700 dark:text-[#b1b8c0]">
                {formatBytes(appStore.overview.host.diskUsedBytes ?? 0)} / {formatBytes(appStore.overview.host.diskTotalBytes)} ({dpct.toFixed(0)}%)
              </span>
            </div>
            <div class="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-[#161b22]">
              <div
                class="h-full rounded-full transition-all {dpct > 88
                  ? 'bg-rose-500'
                  : dpct > 75
                    ? 'bg-amber-400'
                    : 'bg-gradient-to-r from-[#74c2ff] to-[#86e6a9]'}"
                style="width: {dpct}%"
              ></div>
            </div>
          </div>
        {/if}
      </div>

      <!-- Active Stacks -->
      <div class="shadow-box big-padding flex flex-col justify-between">
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Active Stacks
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span class="text-[30px] font-semibold tabular-nums text-slate-900 dark:text-[#f0f6fc]">
            {appStore.overview?.counts.stacksRunning ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">
            / {appStore.overview?.counts.stacksTotal ?? appStore.stacks.length} total
          </span>
        </div>
        <div class="mt-1 text-[13px] text-slate-500 dark:text-[#575c62]">
          {appStore.overview?.counts.stacksExited ?? 0} stopped
        </div>
      </div>

      <!-- Running Containers -->
      <button
        class="shadow-box big-padding flex flex-col justify-between text-left transition hover:border-[#86e6a9]/50 cursor-pointer"
        onclick={() => appStore.navigate({ page: "system", tab: "containers" })}
      >
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Containers
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span class="text-[30px] font-semibold tabular-nums text-emerald-400">
            {appStore.overview?.counts.containersRunning ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">
            / {appStore.overview?.counts.containersTotal ?? appStore.containers.length} running
          </span>
        </div>
        <div class="mt-1 text-[13px] {(appStore.overview?.counts.containersUnhealthy ?? 0) > 0 ? 'text-rose-400' : 'text-slate-500 dark:text-[#575c62]'}">
          {#if (appStore.overview?.counts.containersUnhealthy ?? 0) > 0}
            {appStore.overview?.counts.containersUnhealthy} unhealthy
          {:else}
            {appStore.overview?.host.imagesTotal ?? 0} images cached
          {/if}
        </div>
      </button>

      <!-- Updates Available -->
      <button
        class="shadow-box big-padding flex flex-col justify-between text-left transition hover:border-[#f8a306]/50 cursor-pointer"
        onclick={() => (stackFilter = stackFilter === "updates" ? "all" : "updates")}
      >
        <div class="text-[13.5px] font-medium text-slate-500 dark:text-[#575c62]">
          Updates Available
        </div>
        <div class="mt-2 flex items-baseline gap-2">
          <span
            class="text-[30px] font-semibold tabular-nums {(appStore.overview?.counts
              .updatesAvailable ?? 0) > 0
              ? 'text-[#f8a306]'
              : 'text-slate-900 dark:text-[#f0f6fc]'}"
          >
            {appStore.overview?.counts.updatesAvailable ?? 0}
          </span>
          <span class="text-[14px] text-slate-500 dark:text-[#575c62]">stacks</span>
        </div>
        <div class="mt-1 text-[13px] text-slate-500 dark:text-[#575c62]">
          {(appStore.overview?.counts.updatesAvailable ?? 0) > 0
            ? "Click to filter updates"
            : "All checked images up to date"}
        </div>
      </button>
    </div>

    <!-- Front & Centre: All Stacks (Dockge + Dockpeek + Dockhand unified) -->
    <section class="flex flex-col gap-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <h2>Stacks</h2>
          <div class="flex items-center gap-1">
            <button
              class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'all' ? 'active' : ''}"
              onclick={() => (stackFilter = "all")}
            >
              All ({appStore.stacks.length})
            </button>
            <button
              class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'running' ? 'active' : ''}"
              onclick={() => (stackFilter = "running")}
            >
              Running
            </button>
            <button
              class="pill-tab text-[13px]! py-1! px-3! {stackFilter === 'updates' ? 'active' : ''}"
              onclick={() => (stackFilter = "updates")}
            >
              Updates
            </button>
          </div>
        </div>

        <!-- Cards vs List toggle -->
        <div class="flex items-center rounded-xl border border-slate-200 dark:border-[#1d2634] bg-white dark:bg-[#0d1117] p-0.5">
          <button
            class="rounded-lg p-1.5 transition cursor-pointer {appStore.stackViewMode === 'cards'
              ? 'bg-slate-100 dark:bg-[#161b22] text-[#74c2ff]'
              : 'text-slate-400 hover:text-slate-600'}"
            title="Card grid"
            onclick={() => appStore.setStackViewMode("cards")}
          >
            <LayoutGrid class="h-4 w-4" />
          </button>
          <button
            class="rounded-lg p-1.5 transition cursor-pointer {appStore.stackViewMode === 'list'
              ? 'bg-slate-100 dark:bg-[#161b22] text-[#74c2ff]'
              : 'text-slate-400 hover:text-slate-600'}"
            title="Compact list"
            onclick={() => appStore.setStackViewMode("list")}
          >
            <List class="h-4 w-4" />
          </button>
        </div>
      </div>

      {#if visibleStacks.length === 0}
        <div class="shadow-box big-padding flex flex-col items-center py-14 text-center">
          <Layers class="h-10 w-10 text-slate-400 dark:text-[#575c62] mb-3" />
          <p class="text-[16px] font-medium text-slate-900 dark:text-[#f0f6fc]">
            No stacks match this view
          </p>
          <p class="mt-1 text-[14px] text-slate-500 dark:text-[#575c62]">
            Create your first Compose stack or switch filters above.
          </p>
        </div>
      {:else if appStore.stackViewMode === "cards"}
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2 2xl:grid-cols-3">
          {#each visibleStacks as stack (stack.name)}
            {@const m = appStore.getStackMetrics(stack.name)}
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              class="shadow-box big-padding flex flex-col justify-between gap-4 transition hover:border-[#74c2ff]/45 cursor-pointer group"
              onclick={() =>
                appStore.navigate({ page: "stack-detail", envId: appStore.envId, name: stack.name })}
            >
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span
                      class="truncate text-[17px] font-semibold text-slate-900 dark:text-[#f0f6fc] group-hover:text-[#74c2ff] transition"
                    >
                      {stack.name}
                    </span>
                    {#if !stack.isManaged}
                      <span
                        class="rounded bg-slate-200 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] text-slate-500"
                        title={stack.configFilePath ? `Compose file not found at ${stack.configFilePath}` : "Compose file not found on disk"}
                      >
                        No compose file
                      </span>
                    {/if}
                  </div>
                  <div class="mt-0.5 text-[13px] text-slate-500 dark:text-[#575c62]">
                    {m.runningCount}/{m.totalCount} containers running
                  </div>
                </div>

                <div class="flex items-center gap-2 shrink-0">
                  {#if stack.updateAvailable || appStore.hasStaleContainer(stack.name)}
                    <span
                      class="badge-update inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[12px] font-medium"
                      title={appStore.hasStaleContainer(stack.name)
                        ? "Container is still running an older untagged image — recreate stack to apply"
                        : "Newer image digest available"}
                    >
                      <ArrowUpCircle class="h-3.5 w-3.5" />
                      {appStore.hasStaleContainer(stack.name) && !stack.updateAvailable
                        ? "Recreate"
                        : "Update"}
                    </span>
                  {/if}
                  <StatusPill status={stack.status} />
                </div>
              </div>

              {#if m.links.length > 0}
                <PortPills links={m.links} maxVisible={4} />
              {/if}

              <div class="border-t border-slate-100 dark:border-[#1d2634]/70 pt-3.5">
                {#if m.runningCount > 0}
                  <div class="mx-auto grid w-full max-w-[270px] grid-cols-2 gap-5">
                    <Sparkline
                      label="CPU"
                      valueText="{m.cpuPct.toFixed(1)}%"
                      points={m.cpuHistory}
                      minCeiling={5}
                      formatPoint={(v) => `${v.toFixed(1)}%`}
                      compact
                    />
                    <Sparkline
                      label="RAM"
                      valueText={formatBytes(m.memUsage)}
                      points={m.memBytesHistory}
                      minCeiling={1024 * 1024}
                      formatPoint={formatBytes}
                      accent="mint"
                      compact
                    />
                  </div>
                {:else}
                  <span class="text-[13px] text-slate-400 dark:text-[#575c62]">
                    Idle · no running containers
                  </span>
                {/if}
              </div>
            </div>
          {/each}
        </div>
      {:else}
        <div class="shadow-box big-padding overflow-x-auto">
          <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 min-w-[760px]">
            {#each visibleStacks as stack (stack.name)}
              {@const m = appStore.getStackMetrics(stack.name)}
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <div
                class="calm-row grid grid-cols-12 items-center gap-4 px-3 py-3 cursor-pointer"
                onclick={() =>
                  appStore.navigate({ page: "stack-detail", envId: appStore.envId, name: stack.name })}
              >
                <div class="col-span-3 min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="truncate text-[15.5px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                      {stack.name}
                    </span>
                    {#if stack.updateAvailable || appStore.hasStaleContainer(stack.name)}
                      <span
                        class="badge-update rounded-full px-2 py-0.5 text-[11.5px]"
                        title={appStore.hasStaleContainer(stack.name)
                          ? "Container is running an older untagged image — recreate stack to apply"
                          : "Newer image digest available"}
                      >
                        {appStore.hasStaleContainer(stack.name) && !stack.updateAvailable
                          ? "Recreate"
                          : "Update"}
                      </span>
                    {/if}
                  </div>
                  <div class="text-[13px] text-slate-500 dark:text-[#575c62]">
                    {m.runningCount}/{m.totalCount} running
                  </div>
                </div>

                <div class="col-span-2">
                  <StatusPill status={stack.status} />
                </div>

                <div class="col-span-3">
                  <PortPills links={m.links} maxVisible={3} />
                </div>

                <div class="col-span-4 flex justify-center">
                  {#if m.runningCount > 0}
                    <div class="grid w-full max-w-[270px] grid-cols-2 gap-5">
                      <Sparkline
                        label="CPU"
                        valueText="{m.cpuPct.toFixed(1)}%"
                        points={m.cpuHistory}
                        minCeiling={5}
                        formatPoint={(v) => `${v.toFixed(1)}%`}
                        compact
                      />
                      <Sparkline
                        label="RAM"
                        valueText={formatBytes(m.memUsage)}
                        points={m.memBytesHistory}
                        minCeiling={1024 * 1024}
                        formatPoint={formatBytes}
                        accent="mint"
                        compact
                      />
                    </div>
                  {:else}
                    <span class="text-[13px] text-slate-400 dark:text-[#575c62]">—</span>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        </div>
      {/if}
    </section>

    <!-- Gentle Standalone Containers Section (only shown if any exist) -->
    {#if appStore.standaloneContainers.length > 0}
      <section class="flex flex-col gap-3">
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Box class="h-4 w-4 text-[#86e6a9]" />
            <h2>Standalone Containers</h2>
            <span class="text-[13px] text-slate-500 dark:text-[#575c62]">
              ({appStore.standaloneContainers.length})
            </span>
          </div>
          <button
            class="btn btn-normal btn-sm"
            onclick={() => appStore.navigate({ page: "system", tab: "containers" })}
          >
            <Server class="h-3.5 w-3.5" />
            Open System
          </button>
        </div>

        <div class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {#each appStore.standaloneContainers as c (c.id)}
            {@const st = appStore.statsByContainer[c.id]}
            {@const links = extractLinksFromContainer(c, appStore.activePublicHost)}
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              class="shadow-box big-padding flex flex-col gap-3 transition hover:border-[#86e6a9]/45 cursor-pointer"
              onclick={() =>
                appStore.navigate({ page: "container-detail", envId: appStore.envId, id: c.id })}
            >
              <div class="flex items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="truncate text-[15px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                    {c.name}
                  </div>
                  <div class="truncate font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]" title={c.image}>
                    {formatImageRef(c.image)}
                  </div>
                </div>
                <StatusPill status={c.state} health={c.health} />
              </div>

              {#if links.length > 0}
                <PortPills {links} maxVisible={3} />
              {/if}

              {#if c.state === "running" && st}
                <div class="grid grid-cols-2 gap-3 pt-1">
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
                </div>
              {/if}
            </div>
          {/each}
        </div>
      </section>
    {/if}
  </div>
{/if}
