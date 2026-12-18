<script lang="ts">
  import { onMount } from "svelte";
  import { slide } from "svelte/transition";
  import { AlertTriangle, CheckCircle2, Loader2 } from "lucide-svelte";
  import { appStore } from "./lib/stores/app.svelte";
  import Sidebar from "./lib/components/Sidebar.svelte";
  import CommandPalette from "./lib/components/CommandPalette.svelte";
  import CreateStackModal from "./lib/components/CreateStackModal.svelte";
  import ConfirmDialog from "./lib/components/ConfirmDialog.svelte";
  import AuthView from "./routes/AuthView.svelte";
  import HomeView from "./routes/HomeView.svelte";
  import StackDetailView from "./routes/StackDetailView.svelte";
  import ContainerDetailView from "./routes/ContainerDetailView.svelte";
  import SystemView from "./routes/SystemView.svelte";
  import SettingsView from "./routes/SettingsView.svelte";

  const mountWarnings = $derived.by(() => {
    if (appStore.isAllHosts) {
      return (appStore.fleet?.hosts ?? [])
        .filter((h) => h.overview?.host?.stacksMountIssue || h.environment.stacksMountIssue)
        .map((h) => ({
          hostLabel: appStore.envDisplayName(h.environment.id),
          issue: (h.overview?.host?.stacksMountIssue ?? h.environment.stacksMountIssue)!,
        }));
    }
    const issue =
      appStore.overview?.host?.stacksMountIssue ??
      appStore.environments.find((e) => e.id === appStore.envId)?.stacksMountIssue;
    if (!issue) return [];
    return [{ hostLabel: appStore.envDisplayName(appStore.envId), issue }];
  });

  onMount(() => {
    void appStore.initAuth();
  });
</script>

{#if appStore.authLoading}
  <div class="flex min-h-screen items-center justify-center text-[15px] text-slate-500">
    Loading Docking...
  </div>
{:else if !appStore.user}
  <AuthView />
{:else}
  <div class="flex min-h-screen">
    <Sidebar />
    <main class="flex-1 min-w-0 px-6 py-7 lg:px-10 flex flex-col">
      {#if appStore.selfRestarting}
        <div
          class="mx-auto w-full max-w-[1440px] mb-5 rounded-xl border border-[#74c2ff]/35 bg-[#74c2ff]/10 px-4 py-3 flex items-center gap-3 text-[14px] text-slate-900 dark:text-[#f0f6fc]"
          role="status"
          aria-live="polite"
        >
          <Loader2 class="h-4 w-4 animate-spin text-[#74c2ff] shrink-0" />
          <span>{appStore.selfRestartMessage}</span>
        </div>
      {/if}

      {#each appStore.activeRemoteRestarts as restart (restart.envId)}
        <div
          transition:slide={{ duration: 180 }}
          class="mx-auto w-full max-w-[1440px] mb-5 rounded-xl border px-4 py-3 flex items-center gap-3 text-[14px] {restart.phase === 'recovered'
            ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-950 dark:text-emerald-200'
            : 'border-[#74c2ff]/35 bg-[#74c2ff]/10 text-slate-900 dark:text-[#f0f6fc]'}"
          role="status"
          aria-live="polite"
        >
          {#if restart.phase === "recovered"}
            <CheckCircle2 class="h-4 w-4 text-emerald-400 shrink-0" />
          {:else}
            <Loader2 class="h-4 w-4 animate-spin text-[#74c2ff] shrink-0" />
          {/if}
          <span>{restart.message}</span>
        </div>
      {/each}

      {#if mountWarnings.length > 0 && appStore.route.page !== "stack-detail"}
        <div
          class="mx-auto w-full max-w-[1440px] mb-5 rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-3 flex flex-col gap-2 text-[13.5px] text-amber-950 dark:text-amber-200"
          role="alert"
        >
          {#each mountWarnings as w (w.hostLabel)}
            <div class="flex items-start gap-2.5">
              <AlertTriangle class="h-4 w-4 text-amber-500 dark:text-[#f8a306] shrink-0 mt-0.5" />
              <div>
                <span class="font-semibold">
                  Stacks mount safety warning{#if appStore.hasMultipleHosts} ({w.hostLabel}){/if}:
                </span>
                {" "}{w.issue.message}
                {" "}Deploys on this host are blocked until the mount matches.
              </div>
            </div>
          {/each}
        </div>
      {/if}

      <div class="mx-auto w-full max-w-[1440px] flex-1">
        {#if appStore.route.page === "home"}
          <HomeView />
        {:else if appStore.route.page === "stack-detail"}
          <StackDetailView name={appStore.route.name} />
        {:else if appStore.route.page === "container-detail"}
          <ContainerDetailView id={appStore.route.id} />
        {:else if appStore.route.page === "system"}
          <SystemView tab={appStore.route.tab} />
        {:else if appStore.route.page === "settings"}
          <SettingsView />
        {/if}
      </div>

      {#if (appStore.localBuild ?? appStore.overview?.build)?.version}
        {@const build = appStore.localBuild ?? appStore.overview?.build}
        <footer class="mx-auto w-full max-w-[1440px] mt-10 pt-4 text-center text-[12px] font-mono text-slate-400 dark:text-[#575c62]">
          Version: {build?.version}{#if build?.buildTime} | Build Time: {build.buildTime}{/if}
        </footer>
      {/if}
    </main>
  </div>

  <CommandPalette />
  <CreateStackModal />
  <ConfirmDialog />
{/if}
