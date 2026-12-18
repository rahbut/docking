<script lang="ts">
  import { Search, Layers, Box, LayoutGrid, Server, Shield, Settings, Globe } from "lucide-svelte";
  import { appStore, type RouteView } from "../stores/app.svelte";

  let query = $state("");
  let inputEl: HTMLInputElement | null = $state(null);

  interface PaletteItem {
    id: string;
    label: string;
    meta: string;
    hostBadge?: string;
    kind: "home" | "host" | "stack" | "container" | "system" | "security" | "settings";
    route?: RouteView;
    selectEnvId?: string;
  }

  const items = $derived.by((): PaletteItem[] => {
    const q = query.trim().toLowerCase();
    const base: PaletteItem[] = [
      { id: "nav-home", label: "Overview", meta: "Home · All Stacks", kind: "home", route: { page: "home" } },
    ];

    if (appStore.hasMultipleHosts) {
      base.push({
        id: "host-all",
        label: "Switch to All Hosts",
        meta: `Fleet · ${appStore.environments.length} hosts`,
        kind: "host",
        selectEnvId: "all",
      });
      for (const env of appStore.environments) {
        base.push({
          id: `host-${env.id}`,
          label: `Switch host · ${appStore.envDisplayName(env.id)}`,
          meta: env.connected ? `Online · ${env.endpoint || "local"}` : "Offline",
          kind: "host",
          selectEnvId: env.id,
        });
      }
    }

    if (appStore.hasMultipleHosts && appStore.fleet?.hosts?.length) {
      for (const h of appStore.fleet.hosts) {
        const envId = h.environment.id;
        const hostName = appStore.envDisplayName(envId);
        for (const s of h.stacks ?? []) {
          base.push({
            id: `stack-${envId}-${s.name}`,
            label: s.name,
            meta: `Stack · ${s.status}`,
            hostBadge: hostName,
            kind: "stack",
            route: { page: "stack-detail", envId, name: s.name },
          });
        }
        for (const c of h.containers ?? []) {
          base.push({
            id: `container-${envId}-${c.id}`,
            label: c.name,
            meta: c.stack ? `Container · ${c.stack}` : `Standalone · ${c.image}`,
            hostBadge: hostName,
            kind: "container",
            route: { page: "container-detail", envId, id: c.id },
          });
        }
      }
    } else {
      for (const s of appStore.stacks) {
        base.push({
          id: `stack-${s.name}`,
          label: s.name,
          meta: `Stack · ${s.status}`,
          kind: "stack",
          route: { page: "stack-detail", envId: appStore.envId, name: s.name },
        });
      }
      for (const c of appStore.containers) {
        base.push({
          id: `container-${c.id}`,
          label: c.name,
          meta: c.stack ? `Container · ${c.stack}` : `Standalone · ${c.image}`,
          kind: "container",
          route: { page: "container-detail", envId: appStore.envId, id: c.id },
        });
      }
    }

    base.push(
      { id: "sys-containers", label: "System · All Containers", meta: "Docker Engine", kind: "system", route: { page: "system", tab: "containers" } },
      { id: "sys-images", label: "System · Images", meta: "Docker Engine", kind: "system", route: { page: "system", tab: "images" } },
      { id: "sys-volumes", label: "System · Volumes", meta: "Docker Engine", kind: "system", route: { page: "system", tab: "volumes" } },
      { id: "sys-networks", label: "System · Networks", meta: "Docker Engine", kind: "system", route: { page: "system", tab: "networks" } },
      { id: "sys-security", label: "System · Security & Audit", meta: "Audit Log & CVEs", kind: "security", route: { page: "system", tab: "security" } },
      { id: "nav-settings", label: "Settings", meta: "Hosts & Preferences", kind: "settings", route: { page: "settings" } },
    );

    if (!q) return base.slice(0, 14);
    return base
      .filter(
        (i) =>
          i.label.toLowerCase().includes(q) ||
          i.meta.toLowerCase().includes(q) ||
          (i.hostBadge?.toLowerCase().includes(q) ?? false),
      )
      .slice(0, 14);
  });

  $effect(() => {
    if (appStore.commandPaletteOpen) {
      query = "";
      queueMicrotask(() => inputEl?.focus());
    }
  });

  function handleSelect(item: PaletteItem) {
    appStore.commandPaletteOpen = false;
    if (item.selectEnvId) {
      void appStore.selectEnvironment(item.selectEnvId);
      appStore.navigate({ page: "home" });
      return;
    }
    if (item.route) {
      appStore.navigate(item.route);
    }
  }

  function onKeydown(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      appStore.commandPaletteOpen = !appStore.commandPaletteOpen;
    } else if (e.key === "Escape" && appStore.commandPaletteOpen) {
      appStore.commandPaletteOpen = false;
    }
  }
</script>

<svelte:window onkeydown={onKeydown} />

{#if appStore.commandPaletteOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-start justify-center bg-black/55 backdrop-blur-xs pt-[12vh] px-4"
    onclick={() => (appStore.commandPaletteOpen = false)}
  >
    <div
      class="shadow-box w-full max-w-xl overflow-hidden p-0!"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-center gap-3 border-b border-slate-200 dark:border-[#1d2634] px-4 py-3.5">
        <Search class="h-4 w-4 text-slate-400" />
        <input
          bind:this={inputEl}
          bind:value={query}
          placeholder={appStore.hasMultipleHosts
            ? "Jump to any stack, container, or host across your fleet..."
            : "Jump to any stack, container, or system tool..."}
          class="w-full bg-transparent text-[15px] text-slate-900 dark:text-[#f0f6fc] outline-none"
        />
        <kbd class="rounded border border-slate-300 dark:border-[#1d2634] px-1.5 py-0.5 text-[12px] text-slate-400">
          ESC
        </kbd>
      </div>

      <div class="max-h-96 overflow-y-auto p-2">
        {#if items.length === 0}
          <div class="px-4 py-8 text-center text-[14px] text-slate-500">
            No matching stacks, containers, or views.
          </div>
        {:else}
          {#each items as item (item.id)}
            <button
              class="calm-row flex w-full items-center justify-between px-3 text-left"
              onclick={() => handleSelect(item)}
            >
              <div class="flex items-center gap-3 min-w-0">
                {#if item.kind === "stack"}
                  <Layers class="h-4 w-4 text-[#74c2ff] shrink-0" />
                {:else if item.kind === "container"}
                  <Box class="h-4 w-4 text-[#86e6a9] shrink-0" />
                {:else if item.kind === "host"}
                  <Globe class="h-4 w-4 text-[#74c2ff] shrink-0" />
                {:else if item.kind === "home"}
                  <LayoutGrid class="h-4 w-4 text-slate-400 shrink-0" />
                {:else if item.kind === "system"}
                  <Server class="h-4 w-4 text-slate-400 shrink-0" />
                {:else if item.kind === "security"}
                  <Shield class="h-4 w-4 text-slate-400 shrink-0" />
                {:else}
                  <Settings class="h-4 w-4 text-slate-400 shrink-0" />
                {/if}
                <span class="truncate text-[14.5px] font-medium text-slate-900 dark:text-[#f0f6fc]">
                  {item.label}
                </span>
              </div>
              <div class="flex items-center gap-2 shrink-0 ml-3">
                {#if item.hostBadge}
                  <span class="rounded-md border border-slate-200 dark:border-[#1d2634] bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] font-mono text-slate-600 dark:text-[#b1b8c0]">
                    {item.hostBadge}
                  </span>
                {/if}
                <span class="text-[13px] text-slate-500 dark:text-[#575c62]">
                  {item.meta}
                </span>
              </div>
            </button>
          {/each}
        {/if}
      </div>
    </div>
  </div>
{/if}
