<script lang="ts">
  import { slide } from "svelte/transition";
  import {
    Save,
    Play,
    Square,
    RotateCw,
    ArrowUpCircle,
    Trash2,
    Terminal as TerminalIcon,
    FileText,
    SearchCode,
    FolderOpen,
    Shield,
    ShieldCheck,
    ShieldAlert,
    AlertTriangle,
    X,
  } from "lucide-svelte";
  import {
    api,
    formatBytes,
    formatImageRef,
    formatRate,
    type ContainerDetail,
    type OperationSnapshot,
    type SafePullBlockedMetadata,
    type ScanReport,
    type Stack,
    type StackServiceSecurity,
  } from "../lib/api/client";
  import { appStore, extractLinksFromContainer } from "../lib/stores/app.svelte";
  import StatusPill from "../lib/components/StatusPill.svelte";
  import Sparkline from "../lib/components/Sparkline.svelte";
  import PortPills from "../lib/components/PortPills.svelte";
  import CodeEditor from "../lib/components/CodeEditor.svelte";
  import TerminalView from "../lib/components/TerminalView.svelte";
  import OperationTerminal from "../lib/components/OperationTerminal.svelte";
  import FileBrowser from "../lib/components/FileBrowser.svelte";
  import LogViewer from "../lib/components/LogViewer.svelte";
  import CVEFindingModal from "../lib/components/CVEFindingModal.svelte";
  import SplitButton from "../lib/components/SplitButton.svelte";

  interface Props {
    name: string;
  }
  let { name }: Props = $props();

  let stack = $state<Stack | null>(null);
  let loading = $state(true);
  let activeTab = $state<"compose" | "logs" | "terminal" | "files" | "security" | "inspect">("compose");
  let yamlText = $state("");
  let envText = $state("");
  let dirty = $state(false);
  let saving = $state(false);
  let checkingUpdates = $state(false);
  let errorMsg = $state("");

  // Security & Safe-Pull state
  let stackSecurity = $state<StackServiceSecurity[]>([]);
  let loadingSecurity = $state(false);
  let selectedReport = $state<ScanReport | null>(null);
  let blockedGate = $state<SafePullBlockedMetadata | null>(null);

  // Selected container for Logs / Terminal / Files / Inspect inside the stack workspace
  let selectedContainerId = $state<string>("");
  let inspectData = $state<ContainerDetail | null>(null);

  const stackMetrics = $derived(appStore.getStackMetrics(name));
  const stackContainers = $derived(stackMetrics.containers);
  const staleContainers = $derived(
    stackContainers.filter((c) => c.state === "running" && c.image.startsWith("sha256:")),
  );
  const activeOp = $derived(appStore.getStackOperation(name));
  let completedOpId = $state<string | null>(null);

  const activeContainer = $derived(
    stackContainers.find((c) => c.id === selectedContainerId) ?? stackContainers[0] ?? null,
  );
  const hostMountIssue = $derived(
    appStore.overview?.host?.stacksMountIssue ??
      appStore.environments.find((e) => e.id === appStore.envId)?.stacksMountIssue ??
      null,
  );
  const envRestart = $derived(appStore.getEnvRestart(appStore.envId));
  const isEnvRestarting = $derived(appStore.isEnvRestarting(appStore.envId));
  const hostBuild = $derived(
    appStore.overview?.host.environmentId === appStore.envId
      ? appStore.overview?.build
      : (appStore.fleet?.hosts.find((h) => h.environment.id === appStore.envId)?.overview?.build ??
          appStore.overview?.build),
  );
  const isSelfStack = $derived(
    Boolean(hostBuild?.selfStackName && name === hostBuild.selfStackName),
  );

  async function syncRunningOperation(stackName: string, targetEnvId: string) {
    try {
      const { operations } = await api.listOperations(targetEnvId);
      const running = operations
        .filter((op) => op.target === stackName && op.status === "running")
        .sort((a, b) => b.startedAt.localeCompare(a.startedAt))[0];

      if (running) {
        completedOpId = null;
        appStore.setStackOperation(
          stackName,
          running.id,
          `${running.action} · ${stackName}`,
          targetEnvId,
        );
        return;
      }

      const tracked = appStore.getStackOperation(stackName, targetEnvId);
      if (tracked && Date.now() - tracked.startedAt > 3000) {
        const match = operations.find((op) => op.id === tracked.id);
        if (!match || match.status !== "running") {
          appStore.clearStackOperation(stackName, tracked.id, targetEnvId);
        }
      }
    } catch {
      // ignore transient errors
    }
  }

  let stackLoadSeq = 0;

  async function loadStack() {
    const seq = ++stackLoadSeq;
    const targetName = name;
    const targetEnv = appStore.envId;
    loading = true;
    errorMsg = "";
    try {
      const res = await api.getStack(targetName, targetEnv);
      if (seq !== stackLoadSeq || targetName !== name || targetEnv !== appStore.envId) return;
      stack = res.stack;
      yamlText = res.stack.composeYaml ?? "";
      envText = res.stack.composeEnv ?? "";
      dirty = false;
    } catch (err) {
      if (seq !== stackLoadSeq || targetName !== name || targetEnv !== appStore.envId) return;
      if (!appStore.isEnvRestarting(targetEnv)) {
        errorMsg = err instanceof Error ? err.message : "Failed to load stack";
      }
    } finally {
      if (seq === stackLoadSeq && targetName === name && targetEnv === appStore.envId) {
        loading = false;
      }
    }
  }

  async function refreshStack() {
    const targetName = name;
    const targetEnv = appStore.envId;
    const seq = stackLoadSeq;
    try {
      const res = await api.getStack(targetName, targetEnv);
      if (seq !== stackLoadSeq || targetName !== name || targetEnv !== appStore.envId) return;
      stack = res.stack;
      if (!dirty) {
        yamlText = res.stack.composeYaml ?? "";
        envText = res.stack.composeEnv ?? "";
      }
    } catch {
      // ignore transient refresh errors
    }
  }

  async function loadStackSecurity() {
    const targetName = name;
    const targetEnv = appStore.envId;
    loadingSecurity = true;
    try {
      const res = await api.getStackSecurity(targetName, targetEnv);
      if (targetName !== name || targetEnv !== appStore.envId) return;
      stackSecurity = res.services ?? [];
    } catch {
      // ignore
    } finally {
      if (targetName === name && targetEnv === appStore.envId) {
        loadingSecurity = false;
      }
    }
  }

  $effect(() => {
    const stackName = name;
    const currentEnv = appStore.envId;
    activeTab = "compose";
    selectedContainerId = "";
    completedOpId = null;
    blockedGate = null;
    dirty = false;
    stack = null;
    stackSecurity = [];
    inspectData = null;
    void loadStack();
    void loadStackSecurity();
    void syncRunningOperation(stackName, currentEnv);

    return () => {
      // Clear finished operations when leaving this stack so returning later
      // won't flash stale output (running operations stay tracked and re-attach).
      if (completedOpId) {
        appStore.clearStackOperation(stackName, completedOpId, currentEnv);
      }
    };
  });

  $effect(() => {
    if (envRestart?.phase === "recovered") {
      errorMsg = "";
      void refreshStack();
      void loadStackSecurity();
    }
  });

  $effect(() => {
    const cid = activeContainer?.id ?? "";
    const targetEnv = appStore.envId;
    if (activeTab === "inspect" && cid) {
      inspectData = null;
      api
        .inspectContainer(cid, targetEnv)
        .then((d) => {
          if (activeContainer?.id === cid && appStore.envId === targetEnv) {
            inspectData = d;
          }
        })
        .catch(() => {});
    }
  });

  function openContainerTab(
    containerId: string,
    target: "logs" | "terminal" | "files" | "inspect",
  ) {
    selectedContainerId = containerId;
    activeTab = target;
  }

  async function handleSave() {
    saving = true;
    errorMsg = "";
    try {
      await api.saveStack(
        name,
        { composeYaml: yamlText, composeEnv: envText },
        appStore.envId,
      );
      dirty = false;
      await loadStack();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to save stack";
    } finally {
      saving = false;
    }
  }

  async function runAction(
    action: "deploy" | "stop" | "restart" | "down" | "pull" | "update",
  ) {
    if (dirty && (action === "deploy" || action === "update")) {
      await handleSave();
    }
    completedOpId = null;
    blockedGate = null;
    const targetEnv = appStore.envId;
    const res = await api.runStackAction(name, action, targetEnv);
    appStore.setStackOperation(name, res.operationId, `${action} · ${name}`, targetEnv);
    if (isSelfStack && targetEnv !== "local" && (action === "deploy" || action === "update")) {
      appStore.beginRemoteSelfUpdate(targetEnv, res.operationId, hostBuild?.bootId);
    }
  }

  async function handleSmartUpdate() {
    if (dirty) {
      await handleSave();
    }
    completedOpId = null;
    blockedGate = null;
    const targetEnv = appStore.envId;
    if (appStore.safePullEnabled) {
      const res = await api.safeUpdateStack(name, targetEnv);
      appStore.setStackOperation(name, res.operationId, `safe-update · ${name}`, targetEnv);
      if (isSelfStack && targetEnv !== "local") {
        appStore.beginRemoteSelfUpdate(targetEnv, res.operationId, hostBuild?.bootId);
      }
      return;
    }
    const res = await api.runStackAction(name, "update", targetEnv);
    appStore.setStackOperation(name, res.operationId, `update · ${name}`, targetEnv);
    if (isSelfStack && targetEnv !== "local") {
      appStore.beginRemoteSelfUpdate(targetEnv, res.operationId, hostBuild?.bootId);
    }
  }

  async function handleScanStack() {
    completedOpId = null;
    const res = await api.scanStack(name, appStore.envId);
    appStore.setStackOperation(name, res.operationId, `scan · ${name}`);
  }

  function handleOpDone(snap?: OperationSnapshot) {
    if (activeOp) completedOpId = activeOp.id;
    if (snap?.status === "blocked" && snap.metadata) {
      blockedGate = snap.metadata as SafePullBlockedMetadata;
    }
    void refreshStack();
    void loadStackSecurity();
  }

  async function handleOverrideDeploy() {
    if (!blockedGate) return;
    const summary = blockedGate.services
      .map((b) => `${b.service} (${b.reason})`)
      .join("; ");
    const ok = await appStore.confirm({
      title: "Override Safe-Pull policy?",
      message: `Deploy "${name}" with the newly pulled image despite Safe-Pull blocking it: ${summary}.`,
      confirmLabel: "Deploy Anyway",
      tone: "warning",
    });
    if (!ok) return;
    await runAction("deploy");
  }

  async function handleDelete() {
    const removesDir = Boolean(stack?.inStacksDir);
    const ok = await appStore.confirm({
      title: "Delete stack",
      message: removesDir
        ? `Stop and remove stack "${name}" and delete its directory on disk? This cannot be undone.`
        : `Stop and remove stack "${name}" containers and networks from Docker? Any project files outside the stacks directory will be left untouched.`,
      confirmLabel: "Delete Stack",
      tone: "danger",
    });
    if (!ok) return;
    errorMsg = "";
    try {
      const targetEnv = appStore.envId;
      await api.deleteStack(name, targetEnv);
      appStore.clearStackOperation(name, undefined, targetEnv);
      await appStore.refreshAll();
      appStore.navigate({ page: "home" });
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to delete stack";
    }
  }

  async function handleCheckUpdates() {
    checkingUpdates = true;
    try {
      await api.checkStackUpdates(name, appStore.envId);
      await loadStack();
      await appStore.refreshAll();
    } finally {
      checkingUpdates = false;
    }
  }
</script>

<div class="flex flex-col gap-6">
  <!-- Header & Primary Actions -->
  <div class="flex flex-wrap items-center justify-between gap-4">
    <div class="flex flex-wrap items-center gap-3">
      <h1>{name}</h1>
      {#if appStore.hasMultipleHosts}
        <span class="rounded-full border border-slate-200 dark:border-[#1d2634] bg-slate-100 dark:bg-[#161b22] px-2.5 py-0.5 text-[12.5px] font-mono text-slate-600 dark:text-[#b1b8c0]">
          {appStore.envDisplayName(appStore.envId)}
        </span>
      {/if}
      {#if stack}
        <StatusPill status={stack.status} />
      {/if}
      {#if stack?.updateAvailable}
        <span
          class="badge-update inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[13px] font-medium"
        >
          <ArrowUpCircle class="h-3.5 w-3.5" />
          Update available
        </span>
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-2">
      {#if stack?.isManaged}
        <button class="btn btn-primary" disabled={isEnvRestarting} onclick={() => runAction("deploy")}>
          <Play class="h-4 w-4" />
          Deploy
        </button>
        <SplitButton
          variant={stack?.updateAvailable ? "warning" : "normal"}
          disabled={isEnvRestarting}
          title={appStore.safePullEnabled
            ? "Pull, scan CVEs against Safe-Pull policy, then deploy if clean"
            : "Pull latest images and redeploy"}
          onclick={handleSmartUpdate}
          items={[
            {
              label: checkingUpdates ? "Checking for Updates..." : "Check for Updates",
              description: "Compare local images against registry digests",
              disabled: checkingUpdates || isEnvRestarting,
              onclick: handleCheckUpdates,
            },
            {
              label: "Pull Images Only",
              description: "Download newer images without restarting containers",
              disabled: isEnvRestarting,
              onclick: () => runAction("pull"),
            },
          ]}
        >
          {#if appStore.safePullEnabled}
            <ShieldCheck class="h-4 w-4 {stack?.updateAvailable ? '' : 'text-[#86e6a9]'}" />
            Safe Update
          {:else}
            <ArrowUpCircle class="h-4 w-4" />
            Update
          {/if}
        </SplitButton>
        <button class="btn btn-normal" disabled={isEnvRestarting} onclick={() => runAction("restart")}>
          <RotateCw class="h-4 w-4" />
          Restart
        </button>
        <SplitButton
          disabled={isEnvRestarting}
          title="Stop containers in place"
          onclick={() => runAction("stop")}
          items={[
            {
              label: "Stop",
              description: "Halt containers in place (keep containers & networks)",
              disabled: isEnvRestarting,
              onclick: () => runAction("stop"),
            },
            {
              label: "Down",
              description: "Stop and remove containers & stack networks",
              disabled: isEnvRestarting,
              onclick: () => runAction("down"),
            },
          ]}
        >
          <Square class="h-4 w-4" />
          Stop
        </SplitButton>
        <button class="btn btn-danger" title="Delete Stack" disabled={isEnvRestarting} onclick={handleDelete}>
          <Trash2 class="h-4 w-4" />
        </button>
      {:else if stack}
        <button class="btn btn-normal" disabled={isEnvRestarting} onclick={() => runAction("restart")}>
          <RotateCw class="h-4 w-4" />
          Restart
        </button>
        <SplitButton
          disabled={isEnvRestarting}
          title="Stop containers in place"
          onclick={() => runAction("stop")}
          items={[
            {
              label: "Stop",
              description: "Halt containers in place (keep containers & networks)",
              disabled: isEnvRestarting,
              onclick: () => runAction("stop"),
            },
            {
              label: "Down",
              description: "Stop and remove containers & stack networks",
              disabled: isEnvRestarting,
              onclick: () => runAction("down"),
            },
          ]}
        >
          <Square class="h-4 w-4" />
          Stop
        </SplitButton>
        <button class="btn btn-danger" title="Delete Stack" disabled={isEnvRestarting} onclick={handleDelete}>
          <Trash2 class="h-4 w-4" />
        </button>
      {/if}
    </div>
  </div>

  {#if hostMountIssue}
    <div
      class="rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 flex items-start gap-3 text-[13.5px] text-amber-950 dark:text-amber-200"
      role="alert"
    >
      <AlertTriangle class="h-5 w-5 text-amber-500 dark:text-[#f8a306] shrink-0 mt-0.5" />
      <div>
        <div class="font-semibold text-[14.5px]">
          Stacks mount mismatch detected — Deploy &amp; Update are blocked to protect relative volumes
        </div>
        <p class="mt-1 opacity-90">{hostMountIssue.message}</p>
      </div>
    </div>
  {/if}

  {#if errorMsg}
    <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 p-4 text-[14px] text-rose-400">
      {errorMsg}
    </div>
  {/if}

  <!-- Inline Dockge-style Animated Docker Compose Progress Terminal -->
  {#if activeOp}
    {@const op = activeOp}
    {#key `${op.envId}:${op.id}`}
      <div transition:slide={{ duration: 220 }}>
        <OperationTerminal
          operationId={op.id}
          envId={op.envId}
          label={op.label}
          {isSelfStack}
          inline
          onclose={() => appStore.clearStackOperation(name, op.id, op.envId)}
          ondone={handleOpDone}
        />
      </div>
    {/key}
  {/if}

  <!-- Safe-Pull Blocked Gate Banner -->
  {#if blockedGate}
    <div
      transition:slide={{ duration: 200 }}
      class="rounded-2xl border border-amber-500/40 bg-amber-500/10 p-5 flex flex-col gap-3"
    >
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex items-start gap-3">
          <ShieldAlert class="h-5 w-5 text-[#f8a306] shrink-0 mt-0.5" />
          <div>
            <div class="font-semibold text-[15.5px] text-amber-200">
              Safe-Pull blocked deployment — running containers were not modified
            </div>
            <div class="mt-1 flex flex-col gap-1 text-[13.5px] text-amber-100/85">
              {#each blockedGate.services as b (b.service)}
                <div>
                  <span class="font-mono font-semibold">{b.service}</span>
                  (<span class="font-mono text-[12.5px]">{b.image}</span>): {b.reason}
                </div>
              {/each}
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            class="btn btn-normal btn-sm"
            onclick={() => (activeTab = "security")}
          >
            <Shield class="h-3.5 w-3.5" />
            View CVEs
          </button>
          <button
            class="btn btn-warning btn-sm"
            onclick={handleOverrideDeploy}
          >
            Deploy Anyway (Override)
          </button>
          <button
            class="btn btn-normal btn-sm px-2!"
            title="Dismiss"
            onclick={() => (blockedGate = null)}
          >
            <X class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </div>
  {/if}

  <!-- Services Strip (Dockpeek clickable ports + Dockhand live sparklines + 1-click Logs/Terminal/Inspect) -->
  {#if stackContainers.length > 0}
    <div class="shadow-box big-padding">
      <div class="flex items-center justify-between mb-3">
        <div class="text-[13px] font-semibold uppercase tracking-wider text-slate-400 dark:text-[#575c62]">
          Services ({stackContainers.length})
        </div>
        <span class="font-mono text-[12px] text-slate-400 dark:text-[#575c62]">
          Live · 2m window
        </span>
      </div>

      {#if staleContainers.length > 0 && stack?.isManaged}
        <div class="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2.5 text-[13.5px]">
          <div class="text-amber-300">
            <span class="font-semibold">Outdated image running:</span>
            {" "}{staleContainers.map((c) => c.service || c.name).join(", ")}
            {staleContainers.length === 1 ? " is" : " are"} still on an older untagged image while a newer local image exists.
          </div>
          <button
            class="btn btn-warning btn-sm shrink-0"
            title="Recreate containers with the newer local image (docker compose up -d)"
            onclick={() => runAction("deploy")}
          >
            <Play class="h-3.5 w-3.5" />
            Recreate Stack
          </button>
        </div>
      {/if}

      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60">
        {#each stackContainers as c (c.id)}
          {@const st = appStore.statsByContainer[c.id]}
          {@const links = extractLinksFromContainer(c, appStore.activePublicHost)}
          {@const upd = stack?.updateDetails?.[c.service || ""]}
          {@const isStale = c.state === "running" && c.image.startsWith("sha256:")}
          {@const uptimeText = c.status ? c.status.replace(/\s*\((?:healthy|unhealthy|health:\s*starting)\)\s*$/i, "") : ""}
          <div class="calm-row flex flex-wrap items-center justify-between gap-4 px-2 py-2.5">
            <div class="min-w-[180px]">
              <div class="flex items-center gap-2">
                <span class="text-[15px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                  {c.service || c.name}
                </span>
                <StatusPill status={c.state} health={c.health} />
                {#if isStale}
                  <span
                    class="badge-update rounded-full px-2 py-0.5 text-[11.5px]"
                    title="Running container is on an older untagged image — recreate to apply the newer local image"
                  >
                    Outdated image
                  </span>
                {:else if upd?.updateAvailable}
                  <span class="badge-update rounded-full px-2 py-0.5 text-[11.5px]">
                    Update
                  </span>
                {/if}
              </div>
              <div class="mt-0.5 font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]" title={c.image}>
                {formatImageRef(c.image)}{#if uptimeText}{" · "}{uptimeText}{/if}
              </div>
            </div>

            <div class="flex-1 min-w-[120px]">
              <PortPills {links} maxVisible={4} />
            </div>

            {#if c.state === "running"}
              <div class="grid grid-cols-2 xl:grid-cols-4 gap-4 w-56 xl:w-[440px]">
                <Sparkline
                  label="CPU"
                  valueText="{(st?.cpuPct ?? 0).toFixed(1)}%"
                  points={appStore.cpuHistoryByContainer[c.id] ?? [st?.cpuPct ?? 0]}
                  minCeiling={5}
                  formatPoint={(v) => `${v.toFixed(1)}%`}
                  compact
                />
                <Sparkline
                  label="RAM"
                  valueText={formatBytes(st?.memUsage ?? 0)}
                  points={appStore.memBytesHistoryByContainer[c.id] ?? [st?.memUsage ?? 0]}
                  minCeiling={1024 * 1024}
                  formatPoint={formatBytes}
                  accent="mint"
                  compact
                />
                <Sparkline
                  label="Net"
                  valueText={formatBytes((st?.netRxBytes ?? 0) + (st?.netTxBytes ?? 0))}
                  points={appStore.netHistoryByContainer[c.id] ?? [st?.netBytesPerSec ?? 0]}
                  minCeiling={1024}
                  formatPoint={formatRate}
                  accent="teal"
                  compact
                />
                <Sparkline
                  label="Disk"
                  valueText={formatBytes((st?.blockReadBytes ?? 0) + (st?.blockWriteBytes ?? 0))}
                  points={appStore.diskHistoryByContainer[c.id] ?? [st?.diskBytesPerSec ?? 0]}
                  minCeiling={1024}
                  formatPoint={formatRate}
                  accent="amber"
                  compact
                />
              </div>
            {/if}

            <!-- 1-click container depth right inside the Stack workspace -->
            <div class="flex items-center gap-1.5 shrink-0">
              <button
                class="btn btn-normal btn-sm"
                title="View live logs"
                onclick={() => openContainerTab(c.id, "logs")}
              >
                <FileText class="h-3.5 w-3.5" />
                Logs
              </button>
              <button
                class="btn btn-normal btn-sm"
                title="Open PTY shell"
                disabled={c.state !== "running"}
                onclick={() => openContainerTab(c.id, "terminal")}
              >
                <TerminalIcon class="h-3.5 w-3.5" />
                Shell
              </button>
              <button
                class="btn btn-normal btn-sm"
                title="Browse container files"
                disabled={c.state !== "running"}
                onclick={() => openContainerTab(c.id, "files")}
              >
                <FolderOpen class="h-3.5 w-3.5" />
                Files
              </button>
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Inspect container"
                onclick={() => openContainerTab(c.id, "inspect")}
              >
                <SearchCode class="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        {/each}
      </div>
    </div>
  {/if}

  <!-- Workspace Pill Tabs -->
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="flex items-center gap-2">
      <button
        class="pill-tab {activeTab === 'compose' ? 'active' : ''}"
        onclick={() => (activeTab = "compose")}
      >
        Compose &amp; .env
      </button>
      <button
        class="pill-tab {activeTab === 'logs' ? 'active' : ''}"
        onclick={() => (activeTab = "logs")}
      >
        Logs
      </button>
      <button
        class="pill-tab {activeTab === 'terminal' ? 'active' : ''}"
        onclick={() => (activeTab = "terminal")}
      >
        Terminal
      </button>
      <button
        class="pill-tab {activeTab === 'files' ? 'active' : ''}"
        onclick={() => (activeTab = "files")}
      >
        Files
      </button>
      <button
        class="pill-tab {activeTab === 'security' ? 'active' : ''}"
        onclick={() => {
          activeTab = "security";
          void loadStackSecurity();
        }}
      >
        Security
      </button>
      <button
        class="pill-tab {activeTab === 'inspect' ? 'active' : ''}"
        onclick={() => (activeTab = "inspect")}
      >
        Inspect
      </button>
    </div>

    <!-- Container switcher when on Logs / Terminal / Inspect -->
    {#if activeTab !== "compose" && stackContainers.length > 1}
      <div class="flex items-center gap-2 text-[13.5px]">
        <span class="text-slate-500 dark:text-[#575c62]">Service:</span>
        <select
          class="input-field py-1.5! px-3! w-auto! text-[13.5px]!"
          value={activeContainer?.id ?? ""}
          onchange={(e) => (selectedContainerId = e.currentTarget.value)}
        >
          {#each stackContainers as c (c.id)}
            <option value={c.id}>{c.service || c.name} ({c.state})</option>
          {/each}
        </select>
      </div>
    {/if}
  </div>

  <!-- Tab Body -->
  {#if loading}
    <div class="shadow-box big-padding py-12 text-center text-slate-500">
      Loading stack...
    </div>
  {:else if activeTab === "compose"}
    {#if stack && !stack.isManaged}
      <div class="shadow-box big-padding py-12 text-center flex flex-col items-center gap-2">
        <FileText class="h-9 w-9 text-slate-400 dark:text-[#575c62] mb-1" />
        <p class="text-[15.5px] font-medium text-slate-900 dark:text-[#f0f6fc]">
          Compose file not found on disk
        </p>
        {#if stack.configFilePath}
          <p class="font-mono text-[13px] text-slate-500 dark:text-[#575c62]">
            {stack.configFilePath}
          </p>
        {/if}
        <p class="mt-1 max-w-md text-[13.5px] text-slate-500 dark:text-[#575c62]">
          The compose file this stack was created from is no longer present. You can still inspect logs, files, or restart, stop, or delete its containers above.
        </p>
      </div>
    {:else}
      <div class="grid grid-cols-1 gap-6 xl:grid-cols-12">
        <div class="shadow-box big-padding xl:col-span-8 flex flex-col gap-3">
          <div class="flex items-center justify-between">
            <div>
              <h2>{stack?.composeFileName || "compose.yaml"}</h2>
              <p class="text-[13px] font-mono text-slate-500 dark:text-[#575c62]">
                {stack?.configFilePath || ""}
              </p>
            </div>
            <button
              class="btn btn-primary btn-sm"
              onclick={handleSave}
              disabled={!dirty || saving}
            >
              <Save class="h-3.5 w-3.5" />
              {saving ? "Saving..." : dirty ? "Save Changes" : "Saved"}
            </button>
          </div>
          <CodeEditor
            bind:value={yamlText}
            language="yaml"
            minHeight="460px"
            onchange={() => (dirty = true)}
          />
        </div>

        <div class="shadow-box big-padding xl:col-span-4 flex flex-col gap-3">
          <div>
            <h2>.env</h2>
            <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
              Stack-scoped environment variables
            </p>
          </div>
          <CodeEditor
            bind:value={envText}
            language="env"
            minHeight="460px"
            onchange={() => (dirty = true)}
          />
        </div>
      </div>
    {/if}
  {:else if activeTab === "logs"}
    <div class="shadow-box big-padding">
      {#if !activeContainer}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Deploy this stack to stream container logs.
        </p>
      {:else}
        {#key activeContainer.id}
          <LogViewer
            containerId={activeContainer.id}
            containerName={activeContainer.service || activeContainer.name}
            envId={appStore.envId}
          />
        {/key}
      {/if}
    </div>
  {:else if activeTab === "terminal"}
    <div class="shadow-box big-padding">
      {#if activeContainer && activeContainer.state === "running"}
        {#key activeContainer.id}
          <TerminalView containerId={activeContainer.id} envId={appStore.envId} />
        {/key}
      {:else}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Start a container in this stack to open an interactive PTY terminal.
        </p>
      {/if}
    </div>
  {:else if activeTab === "files"}
    <div class="shadow-box big-padding">
      {#if activeContainer && activeContainer.state === "running"}
        {#key activeContainer.id}
          <FileBrowser kind="container" targetId={activeContainer.id} envId={appStore.envId} />
        {/key}
      {:else}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Start a container in this stack to browse and edit its filesystem.
        </p>
      {/if}
    </div>
  {:else if activeTab === "security"}
    <div class="shadow-box big-padding flex flex-col gap-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2>Image Vulnerabilities</h2>
          <p class="text-[13.5px] text-slate-500 dark:text-[#575c62]">
            Cached by SHA256 digest · Scanner: <span class="font-mono">{appStore.scannerEngine}</span>
          </p>
        </div>
        <button class="btn btn-primary btn-sm" onclick={handleScanStack}>
          <Shield class="h-3.5 w-3.5" />
          Scan Stack Images
        </button>
      </div>

      {#if loadingSecurity && stackSecurity.length === 0}
        <p class="py-8 text-center text-slate-500">Loading security reports...</p>
      {:else if stackSecurity.length === 0}
        <p class="py-8 text-center text-slate-500">No service images found in this stack.</p>
      {:else}
        <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60">
          {#each stackSecurity as svc (svc.service)}
            <div class="calm-row flex flex-wrap items-center justify-between gap-4 px-3 py-3">
              <div class="min-w-0">
                <div class="text-[15px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
                  {svc.service}
                </div>
                <div class="font-mono text-[12.5px] text-slate-500 dark:text-[#575c62] truncate">
                  {svc.image || "(local build)"}
                </div>
              </div>

              {#if svc.report}
                <div class="flex flex-wrap items-center gap-2">
                  <span class="rounded-full border px-2.5 py-0.5 text-[12.5px] font-medium {svc.report.criticalCount > 0 ? 'border-rose-500/40 bg-rose-500/15 text-rose-400' : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'}">
                    {svc.report.criticalCount} Critical
                  </span>
                  <span class="rounded-full border border-amber-500/30 bg-amber-500/10 px-2.5 py-0.5 text-[12.5px] font-medium text-amber-400">
                    {svc.report.highCount} High
                  </span>
                  <span class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
                    {svc.report.mediumCount} Med · {svc.report.lowCount} Low
                  </span>
                  <button
                    class="btn btn-normal btn-sm"
                    onclick={() => (selectedReport = svc.report ?? null)}
                  >
                    View Findings ({svc.report.findings.length})
                  </button>
                </div>
              {:else}
                <span class="text-[13px] text-slate-500 dark:text-[#575c62]">Not scanned yet</span>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {:else if activeTab === "inspect"}
    <div class="shadow-box big-padding">
      {#if !activeContainer}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          No container selected.
        </p>
      {:else if !inspectData}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Inspecting {activeContainer.name}...
        </p>
      {:else}
        <pre
          class="inset-surface font-mono text-[13px] leading-relaxed p-4 overflow-auto text-slate-800 dark:text-[#b1b8c0]"
          style="max-height: 560px;"
        >{JSON.stringify(inspectData.raw, null, 2)}</pre>
      {/if}
    </div>
  {/if}
</div>

<CVEFindingModal
  report={selectedReport}
  envId={appStore.envId}
  onclose={() => (selectedReport = null)}
/>
