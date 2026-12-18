<script lang="ts">
  import { ArrowLeft, Play, Square, RotateCw, Trash2 } from "lucide-svelte";
  import { api, formatBytes, type ContainerDetail } from "../lib/api/client";
  import { appStore } from "../lib/stores/app.svelte";
  import StatusPill from "../lib/components/StatusPill.svelte";
  import SparkBar from "../lib/components/SparkBar.svelte";
  import TerminalView from "../lib/components/TerminalView.svelte";
  import FileBrowser from "../lib/components/FileBrowser.svelte";
  import LogViewer from "../lib/components/LogViewer.svelte";

  interface Props {
    id: string;
  }
  let { id }: Props = $props();

  let detail = $state<ContainerDetail | null>(null);
  let loading = $state(true);
  let tab = $state<"overview" | "logs" | "terminal" | "files" | "inspect">("overview");
  let errorMsg = $state("");
  let resCpu = $state<string>("");
  let resMemMB = $state<string>("");
  let resRestart = $state<string>("no");
  let savingRes = $state(false);
  let resNotice = $state("");
  let actionBusy = $state(false);
  let removing = $state(false);

  const live = $derived(appStore.statsByContainer[id]);
  const fallbackSummary = $derived(appStore.containers.find((c) => c.id === id) ?? null);
  const summary = $derived(detail?.summary ?? fallbackSummary);

  let detailLoadSeq = 0;

  async function loadDetail() {
    const seq = ++detailLoadSeq;
    const targetId = id;
    const targetEnv = appStore.envId;
    loading = true;
    errorMsg = "";
    try {
      const d = await api.inspectContainer(targetId, targetEnv);
      if (seq !== detailLoadSeq || targetId !== id || targetEnv !== appStore.envId) return;
      detail = d;
      const hc = (d.raw as { HostConfig?: { NanoCpus?: number; Memory?: number; RestartPolicy?: { Name?: string } } })?.HostConfig;
      resCpu = hc?.NanoCpus ? String(hc.NanoCpus / 1e9) : "";
      resMemMB = hc?.Memory ? String(Math.round(hc.Memory / (1024 * 1024))) : "";
      resRestart = hc?.RestartPolicy?.Name || "no";
    } catch (err) {
      if (seq !== detailLoadSeq || targetId !== id || targetEnv !== appStore.envId) return;
      errorMsg = err instanceof Error ? err.message : "Failed to inspect container";
    } finally {
      if (seq === detailLoadSeq && targetId === id && targetEnv === appStore.envId) {
        loading = false;
      }
    }
  }

  async function saveResources(e: SubmitEvent) {
    e.preventDefault();
    savingRes = true;
    errorMsg = "";
    resNotice = "";
    try {
      const payload: { cpus?: number; memoryBytes?: number; restartPolicy?: string } = {
        restartPolicy: resRestart,
      };
      if (resCpu.trim() !== "") {
        payload.cpus = Math.max(0, parseFloat(resCpu));
      } else {
        payload.cpus = 0;
      }
      if (resMemMB.trim() !== "") {
        payload.memoryBytes = Math.max(0, Math.round(parseFloat(resMemMB) * 1024 * 1024));
      } else {
        payload.memoryBytes = 0;
      }
      await api.updateContainerResources(id, payload, appStore.envId);
      resNotice = "Container resources updated in place.";
      await loadDetail();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to update resources";
    } finally {
      savingRes = false;
    }
  }

  $effect(() => {
    void id;
    void appStore.envId;
    void loadDetail();
  });

  async function doAction(action: "start" | "stop" | "restart") {
    actionBusy = true;
    errorMsg = "";
    try {
      await api.containerAction(id, action, appStore.envId);
      await loadDetail();
      await appStore.refreshAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : `Failed to ${action} container`;
    } finally {
      actionBusy = false;
    }
  }

  async function handleRemove() {
    const containerName = summary?.name || id.slice(0, 12);
    const isRunning = summary?.state === "running";
    const ok = await appStore.confirm({
      title: "Remove container",
      message: isRunning
        ? `Force stop and remove running container "${containerName}"? This cannot be undone.`
        : `Remove container "${containerName}"? This cannot be undone.`,
      confirmLabel: isRunning ? "Force Remove" : "Remove",
      tone: "danger",
    });
    if (!ok) return;

    removing = true;
    errorMsg = "";
    try {
      await api.removeContainer(id, isRunning, appStore.envId);
      await appStore.refreshAll();
      if (summary?.stack) {
        appStore.navigate({ page: "stack-detail", name: summary.stack });
      } else {
        appStore.navigate({ page: "system", tab: "containers" });
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to remove container";
    } finally {
      removing = false;
    }
  }
</script>

<div class="flex flex-col gap-6">
  <div class="flex flex-wrap items-center justify-between gap-4">
    <div class="flex items-center gap-3">
      <button
        class="btn btn-normal btn-sm"
        onclick={() =>
          summary?.stack
            ? appStore.navigate({ page: "stack-detail", envId: appStore.envId, name: summary.stack })
            : appStore.navigate({ page: "system", tab: "containers" })}
      >
        <ArrowLeft class="h-4 w-4" />
        {summary?.stack ? summary.stack : "System"}
      </button>
      <h1>{summary?.name || id.slice(0, 12)}</h1>
      {#if appStore.hasMultipleHosts}
        <span class="rounded-full border border-slate-200 dark:border-[#1d2634] bg-slate-100 dark:bg-[#161b22] px-2.5 py-0.5 text-[12.5px] font-mono text-slate-600 dark:text-[#b1b8c0]">
          {appStore.envDisplayName(appStore.envId)}
        </span>
      {/if}
      {#if summary}
        <StatusPill status={summary.state} health={summary.health} />
      {/if}
    </div>

    <div class="flex items-center gap-2">
      {#if summary?.state === "running"}
        <button class="btn btn-normal" disabled={actionBusy || removing} onclick={() => doAction("restart")}>
          <RotateCw class="h-4 w-4" />
          Restart
        </button>
        <button class="btn btn-normal" disabled={actionBusy || removing} onclick={() => doAction("stop")}>
          <Square class="h-4 w-4" />
          Stop
        </button>
      {:else}
        <button class="btn btn-primary" disabled={actionBusy || removing} onclick={() => doAction("start")}>
          <Play class="h-4 w-4" />
          Start
        </button>
      {/if}
      <button
        class="btn btn-danger"
        title="Remove container"
        disabled={removing || actionBusy}
        onclick={handleRemove}
      >
        <Trash2 class="h-4 w-4" />
      </button>
    </div>
  </div>

  {#if errorMsg}
    <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 p-4 text-[14px] text-rose-400">
      {errorMsg}
    </div>
  {/if}

  <!-- Pill Tabs -->
  <div class="flex flex-wrap items-center gap-2">
    <button class="pill-tab {tab === 'overview' ? 'active' : ''}" onclick={() => (tab = "overview")}>
      Overview
    </button>
    <button class="pill-tab {tab === 'logs' ? 'active' : ''}" onclick={() => (tab = "logs")}>
      Logs
    </button>
    <button class="pill-tab {tab === 'terminal' ? 'active' : ''}" onclick={() => (tab = "terminal")}>
      Terminal
    </button>
    <button class="pill-tab {tab === 'files' ? 'active' : ''}" onclick={() => (tab = "files")}>
      Files
    </button>
    <button class="pill-tab {tab === 'inspect' ? 'active' : ''}" onclick={() => (tab = "inspect")}>
      Inspect
    </button>
  </div>

  {#if loading}
    <div class="shadow-box big-padding py-12 text-center text-slate-500">
      Inspecting container...
    </div>
  {:else if tab === "overview" && detail}
    <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
      <div class="shadow-box big-padding flex flex-col gap-4">
        <h2>Container Summary</h2>
        <dl class="grid grid-cols-2 gap-4 text-[14px]">
          <div>
            <dt class="text-[13px] text-slate-500 dark:text-[#575c62]">Container ID</dt>
            <dd class="font-mono text-slate-900 dark:text-[#f0f6fc]">{detail.summary.shortId}</dd>
          </div>
          <div>
            <dt class="text-[13px] text-slate-500 dark:text-[#575c62]">Image</dt>
            <dd class="font-mono text-slate-900 dark:text-[#f0f6fc] break-all">{detail.summary.image}</dd>
          </div>
          <div>
            <dt class="text-[13px] text-slate-500 dark:text-[#575c62]">Stack</dt>
            <dd class="text-slate-900 dark:text-[#f0f6fc]">
              {#if detail.summary.stack}
                <button
                  class="text-[#74c2ff] hover:underline cursor-pointer"
                  onclick={() =>
                    appStore.navigate({ page: "stack-detail", name: detail!.summary.stack! })}
                >
                  {detail.summary.stack}
                </button>
              {:else}
                Standalone
              {/if}
            </dd>
          </div>
          <div>
            <dt class="text-[13px] text-slate-500 dark:text-[#575c62]">Created</dt>
            <dd class="text-slate-900 dark:text-[#f0f6fc]">
              {new Date(detail.summary.created).toLocaleString()}
            </dd>
          </div>
        </dl>
      </div>

      <div class="shadow-box big-padding flex flex-col gap-5">
        <h2>Live Telemetry</h2>
        {#if detail.summary.state === "running" && live}
          <SparkBar label="CPU Usage" percent={live.cpuPct} valueText="{live.cpuPct.toFixed(1)}%" />
          <SparkBar
            label="Memory Usage"
            percent={live.memPct}
            valueText="{formatBytes(live.memUsage)} / {formatBytes(live.memLimit)}"
          />
          <div class="grid grid-cols-2 gap-4 pt-2 text-[13.5px]">
            <div>
              <div class="text-slate-500 dark:text-[#575c62]">Network RX</div>
              <div class="font-mono text-slate-900 dark:text-[#f0f6fc]">
                {formatBytes(live.netRxBytes)}
              </div>
            </div>
            <div>
              <div class="text-slate-500 dark:text-[#575c62]">Network TX</div>
              <div class="font-mono text-slate-900 dark:text-[#f0f6fc]">
                {formatBytes(live.netTxBytes)}
              </div>
            </div>
          </div>
        {:else}
          <p class="text-[14px] text-slate-500 dark:text-[#575c62]">
            {detail.summary.state === "running"
              ? "Collecting live metrics..."
              : "Container is not running."}
          </p>
        {/if}
      </div>

      <!-- In-Place Resource Limits & Restart Policy -->
      <div class="shadow-box big-padding lg:col-span-2">
        <div class="flex items-center justify-between mb-4">
          <div>
            <h2>Resources &amp; Restart Policy</h2>
            <p class="text-[13.5px] text-slate-500 dark:text-[#575c62]">
              Update CPU, memory limits, or restart policy in place without recreating the container (leave blank for unlimited).
            </p>
          </div>
        </div>

        <form class="grid grid-cols-1 gap-4 sm:grid-cols-4 items-end" onsubmit={saveResources}>
          <div>
            <label class="block text-[13.5px] font-medium mb-1" for="res-cpu">CPU Limit (cores)</label>
            <input id="res-cpu" type="number" step="0.25" min="0" class="input-field font-mono" bind:value={resCpu} placeholder="Unlimited" />
          </div>
          <div>
            <label class="block text-[13.5px] font-medium mb-1" for="res-mem">Memory Limit (MB)</label>
            <input id="res-mem" type="number" step="64" min="0" class="input-field font-mono" bind:value={resMemMB} placeholder="Unlimited" />
          </div>
          <div>
            <label class="block text-[13.5px] font-medium mb-1" for="res-restart">Restart Policy</label>
            <select id="res-restart" class="input-field" bind:value={resRestart}>
              <option value="no">no</option>
              <option value="always">always</option>
              <option value="unless-stopped">unless-stopped</option>
              <option value="on-failure">on-failure</option>
            </select>
          </div>
          <div>
            <button type="submit" class="btn btn-primary w-full" disabled={savingRes}>
              {savingRes ? "Applying..." : "Apply In-Place"}
            </button>
          </div>
        </form>
        {#if resNotice}
          <p class="mt-3 text-[13.5px] text-emerald-400">{resNotice}</p>
        {/if}
      </div>
    </div>
  {:else if tab === "logs"}
    <div class="shadow-box big-padding">
      <LogViewer
        containerId={id}
        containerName={detail?.summary.name || id.slice(0, 12)}
        envId={appStore.envId}
        height="520px"
      />
    </div>
  {:else if tab === "terminal"}
    <div class="shadow-box big-padding">
      {#if detail?.summary.state === "running"}
        <TerminalView containerId={id} envId={appStore.envId} />
      {:else}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Start the container to attach an interactive PTY terminal.
        </p>
      {/if}
    </div>
  {:else if tab === "files"}
    <div class="shadow-box big-padding">
      {#if detail?.summary.state === "running"}
        <FileBrowser kind="container" targetId={id} envId={appStore.envId} />
      {:else}
        <p class="py-10 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
          Start the container to browse its filesystem.
        </p>
      {/if}
    </div>
  {:else if tab === "inspect" && detail}
    <div class="shadow-box big-padding">
      <pre
        class="inset-surface font-mono text-[13px] leading-relaxed p-4 overflow-auto text-slate-800 dark:text-[#b1b8c0]"
        style="max-height: 600px;"
      >{JSON.stringify(detail.raw, null, 2)}</pre>
    </div>
  {/if}
</div>
