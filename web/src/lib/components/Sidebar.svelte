<script lang="ts">
  import {
    Plus,
    Search,
    Server,
    Settings,
    Sun,
    Moon,
    LogOut,
    ChevronDown,
    ChevronRight,
    Box,
    LayoutGrid,
    Loader2,
    Check,
    Globe,
    ArrowUp,
  } from "lucide-svelte";
  import { appStore } from "../stores/app.svelte";

  let filterText = $state("");
  let standaloneExpanded = $state(true);
  let switcherOpen = $state(false);
  let collapsedHosts = $state<Record<string, boolean>>({});

  const isMac =
    typeof navigator !== "undefined" &&
    /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);
  const shortcutLabel = isMac ? "⌘K" : "Ctrl+K";

  const filteredStacks = $derived(
    appStore.stacks.filter((s) =>
      s.name.toLowerCase().includes(filterText.trim().toLowerCase()),
    ),
  );

  const filteredStandalone = $derived(
    appStore.standaloneContainers.filter((c) =>
      c.name.toLowerCase().includes(filterText.trim().toLowerCase()),
    ),
  );

  const fleetHostsFiltered = $derived.by(() => {
    const q = filterText.trim().toLowerCase();
    const hosts = appStore.fleet?.hosts ?? [];
    return hosts.map((h) => ({
      host: h,
      stacks: (h.stacks ?? []).filter((s) => !q || s.name.toLowerCase().includes(q)),
      standalone: (h.containers ?? []).filter(
        (c) => !c.stack && (!q || c.name.toLowerCase().includes(q)),
      ),
    }));
  });

  const totalOverviewStacks = $derived(
    appStore.isAllHosts
      ? (appStore.fleet?.totals.stacksTotal ?? 0)
      : appStore.stacks.length,
  );

  const totalRunningStacks = $derived(
    appStore.isAllHosts
      ? (appStore.fleet?.totals.stacksRunning ?? 0)
      : (appStore.overview?.counts.stacksRunning ?? 0),
  );

  const allHostsStandaloneCount = $derived(
    fleetHostsFiltered.reduce((acc, g) => acc + g.standalone.length, 0),
  );

  function statusDot(status: string): string {
    switch (status.toLowerCase()) {
      case "running":
        return "bg-emerald-400";
      case "partial":
      case "restarting":
      case "paused":
        return "bg-amber-400";
      case "created":
        return "bg-sky-400";
      default:
        return "bg-slate-400 dark:bg-[#575c62]";
    }
  }

  function toggleHostCollapse(id: string) {
    collapsedHosts = { ...collapsedHosts, [id]: !collapsedHosts[id] };
  }

  function handleWindowClick() {
    if (switcherOpen) switcherOpen = false;
  }

  function pickHost(id: string) {
    switcherOpen = false;
    void appStore.selectEnvironment(id);
  }
</script>

<svelte:window onclick={handleWindowClick} />

<aside
  class="flex h-screen w-72 shrink-0 flex-col border-r border-slate-200 dark:border-[#1d2634] bg-white dark:bg-[#0d1117] px-3.5 py-4 sticky top-0"
>
  <!-- Brand + Home button -->
  <div class="flex items-center justify-between px-1.5 mb-3">
    <button
      class="flex items-center gap-2.5 cursor-pointer group min-w-0"
      onclick={() => appStore.navigate({ page: "home" })}
      title="Home — All Stacks & System Pulse"
    >
      <img
        src="/favicon-192x192.png"
        alt="Docking"
        class="h-10 w-10 shrink-0 object-contain drop-shadow-sm"
      />
      <div class="text-left min-w-0">
        <div
          class="text-[18px] font-semibold tracking-tight text-slate-900 dark:text-[#f0f6fc] leading-tight"
        >
          Docking
        </div>
        {#if !appStore.hasMultipleHosts}
          <div class="flex items-center gap-1.5 text-[12px] text-slate-500 dark:text-[#575c62]">
            <span
              class="h-1.5 w-1.5 rounded-full {appStore.sseConnected
                ? 'bg-emerald-400'
                : 'bg-amber-400'}"
            ></span>
            <span class="truncate max-w-[140px]">
              {appStore.overview?.host.name || "Local Docker"}
            </span>
          </div>
        {:else}
          <div class="flex items-center gap-1.5 text-[12px] text-slate-500 dark:text-[#575c62]">
            {#if appStore.anyEnvProbing}
              <Loader2 class="h-3 w-3 animate-spin text-[#74c2ff] shrink-0" />
            {:else}
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
            {/if}
            <span class="truncate">
              {appStore.environments.filter((e) => e.connected).length}/{appStore.environments.length} hosts
            </span>
          </div>
        {/if}
      </div>
    </button>

    <button
      class="btn btn-primary btn-sm px-2.5! shrink-0"
      title="Create new Compose stack"
      onclick={() => (appStore.createStackOpen = true)}
    >
      <Plus class="h-4 w-4" />
      <span>Compose</span>
    </button>
  </div>

  <!-- Quiet Host Switcher (only shown when >1 host exists) -->
  {#if appStore.hasMultipleHosts}
    <div class="relative mb-3" role="presentation" onclick={(e) => e.stopPropagation()}>
      <button
        type="button"
        class="flex w-full items-center justify-between gap-2 rounded-xl border border-slate-200 dark:border-[#1d2634] bg-slate-50 dark:bg-[#070a10] px-3 py-2 text-[13.5px] font-medium text-slate-800 dark:text-[#f0f6fc] hover:border-[#74c2ff]/60 transition cursor-pointer"
        onclick={() => (switcherOpen = !switcherOpen)}
      >
        <div class="flex items-center gap-2 min-w-0">
          {#if appStore.isAllHosts}
            <Globe class="h-3.5 w-3.5 text-[#74c2ff] shrink-0" />
            <span class="truncate">All Hosts</span>
          {:else}
            {@const cur = appStore.environments.find((e) => e.id === appStore.selectedEnvId)}
            {#if appStore.isEnvRestarting(appStore.selectedEnvId) || appStore.isEnvProbing(appStore.selectedEnvId)}
              <Loader2 class="h-3.5 w-3.5 animate-spin text-[#74c2ff] shrink-0" />
            {:else}
              <span
                class="h-2 w-2 rounded-full shrink-0 {cur?.connected
                  ? 'bg-emerald-400'
                  : 'bg-rose-400'}"
              ></span>
            {/if}
            <span class="truncate">{appStore.envDisplayName(appStore.selectedEnvId)}</span>
          {/if}
        </div>
        <ChevronDown
          class="h-3.5 w-3.5 text-slate-400 shrink-0 transition-transform {switcherOpen
            ? 'rotate-180'
            : ''}"
        />
      </button>

      {#if switcherOpen}
        <div
          class="absolute left-0 right-0 z-30 mt-1.5 rounded-xl border border-slate-200 dark:border-[#1d2634] bg-white dark:bg-[#0d1117] p-1.5 shadow-xl"
        >
          <button
            type="button"
            class="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-[13.5px] text-left hover:bg-slate-100 dark:hover:bg-[#161b22] cursor-pointer {appStore.selectedEnvId === 'all'
              ? 'text-[#74c2ff] font-medium'
              : 'text-slate-700 dark:text-[#b1b8c0]'}"
            onclick={() => pickHost("all")}
          >
            <span class="flex items-center gap-2 min-w-0">
              <Globe class="h-3.5 w-3.5 shrink-0" />
              <span class="truncate">All Hosts</span>
            </span>
            {#if appStore.selectedEnvId === "all"}
              <Check class="h-3.5 w-3.5 shrink-0" />
            {/if}
          </button>

          <div class="my-1 border-t border-slate-100 dark:border-[#1d2634]"></div>

          {#each appStore.environments as env (env.id)}
            <button
              type="button"
              class="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-[13.5px] text-left hover:bg-slate-100 dark:hover:bg-[#161b22] cursor-pointer {appStore.selectedEnvId === env.id
                ? 'text-[#74c2ff] font-medium'
                : 'text-slate-700 dark:text-[#b1b8c0]'}"
              onclick={() => pickHost(env.id)}
            >
              <span class="flex items-center gap-2 min-w-0">
                {#if appStore.isEnvRestarting(env.id) || appStore.isEnvProbing(env.id)}
                  <Loader2 class="h-3 w-3 animate-spin text-[#74c2ff] shrink-0" />
                {:else}
                  <span
                    class="h-2 w-2 rounded-full shrink-0 {env.connected
                      ? 'bg-emerald-400'
                      : 'bg-rose-400'}"
                  ></span>
                {/if}
                <span class="truncate">{appStore.envDisplayName(env.id)}</span>
                {#if env.kind === "local"}
                  <span class="rounded bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.2 text-[10.5px] text-slate-500">
                    local
                  </span>
                {/if}
              </span>
              {#if appStore.selectedEnvId === env.id}
                <Check class="h-3.5 w-3.5 shrink-0" />
              {/if}
            </button>
          {/each}
        </div>
      {/if}
    </div>
  {/if}

  <!-- Search stacks + Command Palette shortcut -->
  <div class="relative mb-3">
    <Search
      class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400"
    />
    <input
      bind:value={filterText}
      placeholder="Filter stacks..."
      class="w-full rounded-xl border border-slate-200 dark:border-[#1d2634] bg-slate-50 dark:bg-[#070a10] pl-8 {isMac
        ? 'pr-11'
        : 'pr-16'} py-1.5 text-[13.5px] text-slate-900 dark:text-[#f0f6fc] outline-none focus:border-[#74c2ff]"
    />
    <button
      class="absolute right-2 top-1/2 -translate-y-1/2 rounded border border-slate-300 dark:border-[#1d2634] px-1.5 py-0.5 text-[11px] font-mono text-slate-400 hover:text-slate-600 dark:hover:text-[#b1b8c0] cursor-pointer"
      title="Open Command Palette ({shortcutLabel})"
      onclick={() => (appStore.commandPaletteOpen = true)}
    >
      {shortcutLabel}
    </button>
  </div>

  <!-- Home overview link -->
  <button
    class="nav-item-link mb-2 h-10! {appStore.route.page === 'home' ? 'active' : ''}"
    onclick={() => appStore.navigate({ page: "home" })}
  >
    <LayoutGrid class="h-4 w-4 shrink-0" />
    <span>Overview</span>
    <span class="ml-auto font-mono text-[12.5px] opacity-70">
      {totalOverviewStacks}
    </span>
  </button>

  <!-- Primary Spine: Stacks List -->
  <div class="flex items-center justify-between px-2.5 pb-1.5 pt-1">
    <span class="text-[11.5px] font-semibold uppercase tracking-wider text-slate-400 dark:text-[#575c62]">
      Stacks
    </span>
    <span class="font-mono text-[11.5px] text-slate-400 dark:text-[#575c62]">
      {totalRunningStacks}/{totalOverviewStacks}
    </span>
  </div>

  <nav class="flex-1 overflow-y-auto pr-0.5 flex flex-col gap-0.5">
    {#if appStore.isAllHosts}
      <!-- All Hosts mode: stacks grouped under collapsible host headers -->
      {#each fleetHostsFiltered as group (group.host.environment.id)}
        {@const env = group.host.environment}
        {@const collapsed = Boolean(collapsedHosts[env.id])}
        {@const envRestart = appStore.getEnvRestart(env.id)}
        {@const envRestarting = appStore.isEnvRestarting(env.id)}
        {@const envProbing = appStore.isEnvProbing(env.id)}
        <div class="mb-2">
          <button
            class="flex w-full items-center justify-between px-2 py-1.5 text-[12px] font-semibold text-slate-500 dark:text-[#8b949e] hover:text-slate-800 dark:hover:text-[#f0f6fc] cursor-pointer"
            onclick={() => toggleHostCollapse(env.id)}
          >
            <span class="flex items-center gap-1.5 min-w-0">
              {#if collapsed}
                <ChevronRight class="h-3.5 w-3.5 shrink-0 opacity-70" />
              {:else}
                <ChevronDown class="h-3.5 w-3.5 shrink-0 opacity-70" />
              {/if}
              {#if envRestarting || envProbing}
                <Loader2 class="h-3 w-3 animate-spin text-[#74c2ff] shrink-0" />
              {:else}
                <span
                  class="h-1.5 w-1.5 rounded-full shrink-0 {env.connected
                    ? 'bg-emerald-400'
                    : 'bg-rose-400'}"
                ></span>
              {/if}
              <span class="truncate">{appStore.envDisplayName(env.id)}</span>
            </span>
            <span class="font-mono text-[11px] shrink-0 ml-1 {envRestarting || envProbing ? 'text-[#74c2ff]' : 'opacity-70'}">
              {envRestarting
                ? envRestart?.phase === "updating"
                  ? "updating"
                  : "restarting"
                : envProbing
                  ? "checking"
                  : env.connected
                    ? group.stacks.length
                    : "offline"}
            </span>
          </button>

          {#if !collapsed}
            {#if envProbing && !envRestarting}
              <div class="px-5 py-1.5 text-[12px] text-slate-400 dark:text-[#575c62]">
                Checking host…
              </div>
            {:else if !env.connected && !envRestarting}
              <div class="px-5 py-1.5 text-[12px] text-rose-400/80">
                Host unreachable
              </div>
            {:else if group.stacks.length === 0}
              <div class="px-5 py-1.5 text-[12px] {envRestarting ? 'text-[#74c2ff]' : 'text-slate-400 dark:text-[#575c62]'}">
                {envRestarting ? "Restarting agent…" : filterText ? "No match" : "No stacks"}
              </div>
            {:else}
              <div class="flex flex-col gap-0.5">
                {#each group.stacks as stack (env.id + ":" + stack.name)}
                  {@const active =
                    appStore.route.page === "stack-detail" &&
                    appStore.route.name === stack.name &&
                    (appStore.route.envId || appStore.envId) === env.id}
                  {@const stale = appStore.hasFleetStaleContainer(group.host, stack.name)}
                  <button
                    class="nav-item-link h-[40px]! px-2.5! pl-4! {active ? 'active' : ''}"
                    onclick={() =>
                      appStore.navigate({ page: "stack-detail", envId: env.id, name: stack.name })}
                  >
                    <span class="h-2.5 w-2.5 rounded-full shrink-0 {statusDot(stack.status)}"></span>
                    <span class="truncate text-[14px]">{stack.name}</span>
                    <div class="ml-auto flex items-center gap-1.5 shrink-0">
                      {#if stack.updateAvailable || stale}
                        <span
                          class="inline-flex text-amber-600 dark:text-[#f8a306]"
                          title={stale
                            ? "Running outdated image — recreate needed"
                            : "Update available"}
                        >
                          <ArrowUp class="h-4 w-4" strokeWidth={2.5} />
                        </span>
                      {/if}
                    </div>
                  </button>
                {/each}
              </div>
            {/if}
          {/if}
        </div>
      {/each}

      {#if allHostsStandaloneCount > 0}
        <div class="mt-2 pt-2 border-t border-slate-100 dark:border-[#1d2634]/70">
          <button
            class="flex w-full items-center justify-between px-2.5 pb-1.5 text-[11.5px] font-semibold uppercase tracking-wider text-slate-400 dark:text-[#575c62] hover:text-slate-600 dark:hover:text-[#b1b8c0] cursor-pointer"
            onclick={() => (standaloneExpanded = !standaloneExpanded)}
          >
            <span class="flex items-center gap-1">
              {#if standaloneExpanded}
                <ChevronDown class="h-3.5 w-3.5" />
              {:else}
                <ChevronRight class="h-3.5 w-3.5" />
              {/if}
              Standalone
            </span>
            <span class="font-mono">{allHostsStandaloneCount}</span>
          </button>

          {#if standaloneExpanded}
            <div class="flex flex-col gap-0.5">
              {#each fleetHostsFiltered as group (group.host.environment.id)}
                {#each group.standalone as c (group.host.environment.id + ":" + c.id)}
                  {@const envId = group.host.environment.id}
                  {@const active =
                    appStore.route.page === "container-detail" &&
                    appStore.route.id === c.id &&
                    (appStore.route.envId || appStore.envId) === envId}
                  <button
                    class="nav-item-link h-[40px]! px-2.5! {active ? 'active' : ''}"
                    onclick={() =>
                      appStore.navigate({ page: "container-detail", envId, id: c.id })}
                  >
                    <Box class="h-3.5 w-3.5 shrink-0 opacity-70" />
                    <span class="truncate text-[13.5px]">{c.name}</span>
                    <span class="ml-auto text-[11px] font-mono text-slate-400 dark:text-[#575c62] truncate max-w-[64px]">
                      {appStore.envDisplayName(envId)}
                    </span>
                    <span class="h-2 w-2 rounded-full shrink-0 {statusDot(c.state)}"></span>
                  </button>
                {/each}
              {/each}
            </div>
          {/if}
        </div>
      {/if}
    {:else}
      <!-- Single-Host Mode (unchanged calm Dockge-style rail) -->
      {#if filteredStacks.length === 0}
        <div class="px-3 py-6 text-center text-[13px] text-slate-500 dark:text-[#575c62]">
          {filterText ? "No matching stacks" : "No stacks yet"}
        </div>
      {:else}
        {#each filteredStacks as stack (stack.name)}
          {@const active =
            appStore.route.page === "stack-detail" && appStore.route.name === stack.name}
          <button
            class="nav-item-link h-[44px]! px-2.5! {active ? 'active' : ''}"
            onclick={() =>
              appStore.navigate({ page: "stack-detail", envId: appStore.envId, name: stack.name })}
          >
            <span class="h-2.5 w-2.5 rounded-full shrink-0 {statusDot(stack.status)}"></span>
            <span class="truncate text-[14.5px]">{stack.name}</span>
            <div class="ml-auto flex items-center gap-1.5 shrink-0">
              {#if stack.updateAvailable || appStore.hasStaleContainer(stack.name)}
                <span
                  class="inline-flex text-amber-600 dark:text-[#f8a306]"
                  title={appStore.hasStaleContainer(stack.name)
                    ? "Running outdated image — recreate needed"
                    : "Update available"}
                >
                  <ArrowUp class="h-4 w-4" strokeWidth={2.5} />
                </span>
              {/if}
            </div>
          </button>
        {/each}
      {/if}

      <!-- Optional Standalone Containers group (only shown if any exist) -->
      {#if filteredStandalone.length > 0}
        <div class="mt-4 pt-2 border-t border-slate-100 dark:border-[#1d2634]/70">
          <button
            class="flex w-full items-center justify-between px-2.5 pb-1.5 text-[11.5px] font-semibold uppercase tracking-wider text-slate-400 dark:text-[#575c62] hover:text-slate-600 dark:hover:text-[#b1b8c0] cursor-pointer"
            onclick={() => (standaloneExpanded = !standaloneExpanded)}
          >
            <span class="flex items-center gap-1">
              {#if standaloneExpanded}
                <ChevronDown class="h-3.5 w-3.5" />
              {:else}
                <ChevronRight class="h-3.5 w-3.5" />
              {/if}
              Standalone
            </span>
            <span class="font-mono">{filteredStandalone.length}</span>
          </button>

          {#if standaloneExpanded}
            <div class="flex flex-col gap-0.5">
              {#each filteredStandalone as c (c.id)}
                {@const active =
                  appStore.route.page === "container-detail" && appStore.route.id === c.id}
                <button
                  class="nav-item-link h-[40px]! px-2.5! {active ? 'active' : ''}"
                  onclick={() =>
                    appStore.navigate({ page: "container-detail", envId: appStore.envId, id: c.id })}
                >
                  <Box class="h-3.5 w-3.5 shrink-0 opacity-70" />
                  <span class="truncate text-[13.5px]">{c.name}</span>
                  <span
                    class="ml-auto h-2 w-2 rounded-full shrink-0 {statusDot(c.state)}"
                  ></span>
                </button>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
    {/if}
  </nav>

  <!-- Quiet Utility Footer: System (plumbing) + Settings -->
  <div class="mt-3 flex flex-col gap-0.5 border-t border-slate-200 dark:border-[#1d2634] pt-3">
    <button
      class="nav-item-link h-[40px]! {appStore.route.page === 'system' ? 'active' : ''}"
      onclick={() =>
        appStore.navigate({
          page: "system",
          tab: appStore.anySecurityScanRunning
            ? "security"
            : appStore.anyImageOpRunning
              ? "images"
              : "containers",
        })}
    >
      <Server class="h-4 w-4 shrink-0" />
      <span>System</span>
      {#if appStore.anySecurityScanRunning || appStore.anyImageOpRunning}
        <span class="ml-auto inline-flex items-center gap-1.5 text-[12px] text-[#74c2ff]">
          <Loader2 class="h-3 w-3 animate-spin" />
          {appStore.anySecurityScanRunning || appStore.anyImageScanRunning
            ? "Scanning"
            : "Pulling"}
        </span>
      {/if}
    </button>

    <button
      class="nav-item-link h-[40px]! {appStore.route.page === 'settings' ? 'active' : ''}"
      onclick={() => appStore.navigate({ page: "settings" })}
    >
      <Settings class="h-4 w-4 shrink-0" />
      <span>Settings</span>
    </button>

    <div class="mt-1.5 flex items-center justify-between px-2 pt-1">
      <span class="truncate text-[13px] font-medium text-slate-600 dark:text-[#b1b8c0]">
        {appStore.user?.username}
      </span>
      <div class="flex items-center gap-0.5">
        <button
          class="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 dark:hover:bg-[#161b22] cursor-pointer"
          title="Toggle light/dark theme"
          onclick={() => appStore.toggleTheme()}
        >
          {#if appStore.theme === "dark"}
            <Sun class="h-4 w-4" />
          {:else}
            <Moon class="h-4 w-4" />
          {/if}
        </button>
        <button
          class="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 dark:hover:bg-[#161b22] cursor-pointer"
          title="Sign out"
          onclick={() => appStore.logout()}
        >
          <LogOut class="h-4 w-4" />
        </button>
      </div>
    </div>
  </div>
</aside>
