<script lang="ts">
  import { slide } from "svelte/transition";
  import { Shield, Activity, Search, RefreshCw, ShieldCheck, Loader2 } from "lucide-svelte";
  import {
    api,
    type AuditLog,
    type CVEScanSummary,
    type ScannerStatus,
    type ScanReport,
  } from "../lib/api/client";
  import { appStore, type SystemTab } from "../lib/stores/app.svelte";
  import ContainersView from "./ContainersView.svelte";
  import ImagesTab from "./ImagesTab.svelte";
  import VolumesTab from "./VolumesTab.svelte";
  import NetworksTab from "./NetworksTab.svelte";
  import OperationTerminal from "../lib/components/OperationTerminal.svelte";
  import CVEFindingModal from "../lib/components/CVEFindingModal.svelte";

  interface Props {
    tab: SystemTab;
  }
  let { tab }: Props = $props();

  let auditLogs = $state<AuditLog[]>([]);
  let auditQuery = $state("");
  let auditEnv = $state("");
  let auditResource = $state("");
  let auditOutcome = $state("");

  // CVE dashboard state
  let scans = $state<CVEScanSummary[]>([]);
  let totals = $state({
    scannedImages: 0,
    critical: 0,
    fixableCritical: 0,
    high: 0,
    medium: 0,
    low: 0,
  });
  let scannerStatus = $state<ScannerStatus | null>(null);
  let startingScan = $state(false);
  let selectedReport = $state<ScanReport | null>(null);
  let securityError = $state("");

  const activeEnvScanOp = $derived(appStore.getSecurityScanOp(appStore.envId));
  const scanRunning = $derived(startingScan || Boolean(activeEnvScanOp?.running));

  async function loadAudit() {
    try {
      const res = await api.auditLogs({
        q: auditQuery.trim() || undefined,
        environmentId: auditEnv || undefined,
        resourceType: auditResource || undefined,
        outcome: auditOutcome || undefined,
      });
      auditLogs = res.logs ?? [];
    } catch {
      // ignore
    }
  }

  async function loadSecurity() {
    const reqStartedAt = Date.now();
    const targetEnv = appStore.envId;
    const [scanRes, statusRes] = await Promise.allSettled([
      api.listCVEScans(targetEnv),
      api.securityStatus(targetEnv),
    ]);
    if (targetEnv !== appStore.envId) return;
    if (scanRes.status === "fulfilled") {
      scans = scanRes.value.scans ?? [];
      totals = scanRes.value.totals;
      const currentOp = appStore.getSecurityScanOp(targetEnv);
      if (scanRes.value.activeScan && scanRes.value.activeScan.status === "running") {
        appStore.setSecurityScanOp(
          scanRes.value.activeScan.id,
          "scan · all in-use images",
          true,
          targetEnv,
        );
      } else if (currentOp?.running && reqStartedAt >= currentOp.startedAt) {
        appStore.markSecurityScanDone(currentOp.id, targetEnv);
      }
    }
    if (statusRes.status === "fulfilled") {
      scannerStatus = statusRes.value.scanner;
    }
  }

  async function handleScanAll() {
    if (scanRunning) return;
    securityError = "";
    startingScan = true;
    try {
      const res = await api.scanAllImages(appStore.envId);
      appStore.setSecurityScanOp(res.operationId, "scan · all in-use images", true, appStore.envId);
    } catch (err) {
      securityError = err instanceof Error ? err.message : "Failed to start vulnerability scan";
    } finally {
      startingScan = false;
    }
  }

  async function openReport(digest: string) {
    securityError = "";
    try {
      selectedReport = await api.getCVEScan(digest, appStore.envId);
    } catch (err) {
      securityError = err instanceof Error ? err.message : "Failed to load CVE report";
    }
  }

  $effect(() => {
    if (tab === "security") {
      void auditQuery;
      void auditEnv;
      void auditResource;
      void auditOutcome;
      void loadAudit();
    }
  });

  $effect(() => {
    if (tab === "security") {
      const currentEnv = appStore.envId;
      void loadSecurity();
      return () => {
        const op = appStore.getSecurityScanOp(currentEnv);
        if (op && !op.running) {
          appStore.clearSecurityScanOp(op.id, currentEnv);
        }
      };
    }
  });

  // Poll scan results while a background scan-all is running so counts and rows
  // update live as each image completes.
  $effect(() => {
    if (tab !== "security" || !activeEnvScanOp?.running) return;
    const timer = setInterval(() => {
      void loadSecurity();
    }, 4000);
    return () => clearInterval(timer);
  });

  const tabs: { id: SystemTab; label: string }[] = [
    { id: "containers", label: "All Containers" },
    { id: "images", label: "Images" },
    { id: "volumes", label: "Volumes" },
    { id: "networks", label: "Networks" },
    { id: "security", label: "Security & Audit" },
  ];
</script>

<div class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-4">
    <div>
      <h1>System</h1>
      <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
        Host-level Docker Engine resources, vulnerability scans, live events, and audit logs.
      </p>
    </div>

    {#if appStore.hasMultipleHosts}
      <div class="flex flex-wrap items-center gap-1.5">
        {#each appStore.environments as env (env.id)}
          {@const isActive = appStore.envId === env.id}
          {@const envScanning = Boolean(appStore.getSecurityScanOp(env.id)?.running)}
          {@const envRestarting = appStore.isEnvRestarting(env.id)}
          <button
            class="pill-tab text-[13px]! py-1.5! px-3! inline-flex items-center gap-1.5 {isActive ? 'active' : ''}"
            onclick={() => void appStore.setConcreteHost(env.id, true)}
          >
            {#if envRestarting || envScanning}
              <Loader2
                class="h-3 w-3 animate-spin shrink-0 {isActive
                  ? 'text-[#020b05]'
                  : 'text-[#74c2ff]'}"
              />
            {:else}
              <span
                class="h-1.5 w-1.5 rounded-full {env.connected
                  ? isActive
                    ? 'bg-[#020b05]'
                    : 'bg-emerald-400'
                  : isActive
                    ? 'bg-rose-600'
                    : 'bg-rose-400'}"
              ></span>
            {/if}
            {appStore.envDisplayName(env.id)}
          </button>
        {/each}
      </div>
    {/if}
  </div>

  <!-- Quiet System Pill Tabs -->
  <div class="flex flex-wrap items-center gap-2">
    {#each tabs as t (t.id)}
      <button
        class="pill-tab {tab === t.id ? 'active' : ''}"
        onclick={() => appStore.navigate({ page: "system", tab: t.id })}
      >
        {t.label}
      </button>
    {/each}
  </div>

  {#if tab === "containers"}
    <ContainersView embedded />
  {:else if tab === "images"}
    {#key appStore.envId}
      <ImagesTab />
    {/key}
  {:else if tab === "volumes"}
    {#key appStore.envId}
      <VolumesTab />
    {/key}
  {:else if tab === "networks"}
    {#key appStore.envId}
      <NetworksTab />
    {/key}
  {:else if tab === "security"}
    <div class="flex flex-col gap-6">
      <!-- Aggregated CVE Overview -->
      <div class="shadow-box big-padding flex flex-col gap-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-2.5">
            <ShieldCheck class="h-5 w-5 text-[#74c2ff]" />
            <div>
              <h2>Vulnerability Scans</h2>
              <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
                {#if scannerStatus}
                  Scanner: <span class="font-mono">{scannerStatus.engine}</span>
                  ({scannerStatus.ready ? `ready via ${scannerStatus.via}` : `~${scannerStatus.approxMb} MB image pulled on first scan`})
                {/if}
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <button
              class="btn btn-normal btn-sm"
              onclick={() => appStore.navigate({ page: "settings" })}
            >
              Configure Policy
            </button>
            <button
              class="btn btn-primary btn-sm"
              disabled={scanRunning}
              onclick={handleScanAll}
            >
              {#if scanRunning}
                <Loader2 class="h-3.5 w-3.5 animate-spin" />
                Scanning...
              {:else}
                <Shield class="h-3.5 w-3.5" />
                Scan In-Use Images
              {/if}
            </button>
          </div>
        </div>

        {#if activeEnvScanOp}
          {@const op = activeEnvScanOp}
          {#key `${op.envId}:${op.id}`}
            <div transition:slide={{ duration: 220 }}>
              <OperationTerminal
                operationId={op.id}
                envId={op.envId}
                label={op.label}
                inline
                autoHideMs={3500}
                onclose={() => appStore.clearSecurityScanOp(op.id, op.envId)}
                ondone={() => {
                  appStore.markSecurityScanDone(op.id, op.envId);
                  if (op.envId === appStore.envId) {
                    void loadSecurity();
                    void loadAudit();
                  }
                }}
              />
            </div>
          {/key}
        {/if}

        <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div class="inset-surface px-4 py-3">
            <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Scanned Images</div>
            <div class="mt-1 text-[24px] font-semibold tabular-nums text-slate-900 dark:text-[#f0f6fc]">
              {totals.scannedImages}
            </div>
          </div>
          <div class="inset-surface px-4 py-3">
            <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Critical</div>
            <div class="mt-1 text-[24px] font-semibold tabular-nums {totals.critical > 0 ? 'text-rose-400' : 'text-emerald-400'}">
              {totals.critical}
            </div>
          </div>
          <div class="inset-surface px-4 py-3">
            <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">High</div>
            <div class="mt-1 text-[24px] font-semibold tabular-nums {totals.high > 0 ? 'text-amber-400' : 'text-slate-900 dark:text-[#f0f6fc]'}">
              {totals.high}
            </div>
          </div>
          <div class="inset-surface px-4 py-3">
            <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Medium / Low</div>
            <div class="mt-1 text-[24px] font-semibold tabular-nums text-slate-900 dark:text-[#f0f6fc]">
              {totals.medium} <span class="text-[15px] text-slate-500">/ {totals.low}</span>
            </div>
          </div>
        </div>

        {#if securityError}
          <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-2.5 text-[13.5px] text-rose-400">
            {securityError}
          </div>
        {/if}

        {#if scans.length === 0}
          <p class="py-6 text-center text-[14px] text-slate-500 dark:text-[#575c62]">
            No cached image scans yet. Click <strong>Scan In-Use Images</strong> above or scan individual stacks/images.
          </p>
        {:else}
          <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60">
            {#each scans as sc (sc.imageDigest)}
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <div
                class="calm-row flex flex-wrap items-center justify-between gap-3 px-3 py-2.5 cursor-pointer"
                onclick={() => openReport(sc.imageDigest)}
              >
                <div class="min-w-0">
                  <div class="font-mono text-[14px] font-medium text-slate-900 dark:text-[#f0f6fc] truncate">
                    {sc.imageRef}
                  </div>
                  <div class="font-mono text-[12px] text-slate-500 dark:text-[#575c62]">
                    {sc.scanner} · {new Date(sc.scannedAt).toLocaleString()}
                  </div>
                </div>
                <div class="flex items-center gap-2">
                  <span class="rounded-full border px-2.5 py-0.5 text-[12px] font-mono font-medium {sc.criticalCount > 0 ? 'border-rose-500/40 bg-rose-500/15 text-rose-400' : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'}">
                    {sc.criticalCount} Critical
                  </span>
                  <span class="rounded-full border border-amber-500/30 bg-amber-500/10 px-2.5 py-0.5 text-[12px] font-mono font-medium text-amber-400">
                    {sc.highCount} High
                  </span>
                  <span class="text-[12.5px] font-mono text-slate-500 dark:text-[#575c62]">
                    {sc.mediumCount}M · {sc.lowCount}L
                  </span>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>

      <!-- Audit Log + Live Events -->
      <div class="grid grid-cols-1 gap-6 xl:grid-cols-12">
        <div class="shadow-box big-padding xl:col-span-7 flex flex-col gap-4">
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-2.5">
              <Shield class="h-5 w-5 text-[#86e6a9]" />
              <h2>Audit Log</h2>
            </div>
            <button class="btn btn-normal btn-sm px-2!" title="Refresh" onclick={loadAudit}>
              <RefreshCw class="h-3.5 w-3.5" />
            </button>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <div class="relative flex-1 min-w-[180px]">
              <Search class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
              <input
                bind:value={auditQuery}
                placeholder="Filter actor, target, action, IP..."
                class="input-field py-1.5! pl-9! text-[13.5px]!"
              />
            </div>
            {#if appStore.hasMultipleHosts}
              <select class="input-field py-1.5! px-2.5! w-auto! text-[13px]!" bind:value={auditEnv}>
                <option value="">All hosts</option>
                {#each appStore.environments as env (env.id)}
                  <option value={env.id}>{appStore.envDisplayName(env.id)}</option>
                {/each}
              </select>
            {/if}
            <select class="input-field py-1.5! px-2.5! w-auto! text-[13px]!" bind:value={auditResource}>
              <option value="">All resources</option>
              <option value="environment">environment</option>
              <option value="stack">stack</option>
              <option value="container">container</option>
              <option value="image">image</option>
              <option value="volume">volume</option>
              <option value="network">network</option>
              <option value="security">security</option>
              <option value="security_policy">security_policy</option>
              <option value="auth">auth</option>
              <option value="passkey">passkey</option>
              <option value="api_token">api_token</option>
              <option value="settings">settings</option>
            </select>
            <select class="input-field py-1.5! px-2.5! w-auto! text-[13px]!" bind:value={auditOutcome}>
              <option value="">Any outcome</option>
              <option value="ok">ok</option>
              <option value="blocked">blocked</option>
              <option value="denied">denied</option>
              <option value="error">error</option>
            </select>
          </div>

          {#if auditLogs.length === 0}
            <p class="py-8 text-center text-[14px] text-slate-500 dark:text-[#575c62]">
              No matching audit entries.
            </p>
          {:else}
            <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60 max-h-[420px] overflow-y-auto">
              {#each auditLogs as entry (entry.id)}
                <div class="calm-row flex flex-wrap items-center justify-between gap-3 px-3 py-2.5 text-[14px]">
                  <div class="flex items-center gap-2.5 min-w-0">
                    <span
                      class="h-2 w-2 rounded-full shrink-0 {entry.outcome === 'ok'
                        ? 'bg-emerald-400'
                        : entry.outcome === 'blocked'
                          ? 'bg-amber-400'
                          : 'bg-rose-400'}"
                    ></span>
                    <span class="font-medium text-slate-900 dark:text-[#f0f6fc]">
                      {entry.actorUsername || "system"}
                    </span>
                    {#if appStore.hasMultipleHosts && entry.environmentId}
                      <span class="rounded bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] font-mono text-slate-500 dark:text-[#b1b8c0]">
                        {appStore.envDisplayName(entry.environmentId)}
                      </span>
                    {/if}
                    <span class="font-mono text-[#74c2ff]">
                      {entry.resourceType}.{entry.action}
                    </span>
                    {#if entry.resourceId}
                      <span class="font-mono text-[13px] text-slate-500 dark:text-[#575c62] truncate">
                        {entry.resourceId}
                      </span>
                    {/if}
                  </div>
                  <div class="flex items-center gap-3 text-[12.5px] text-slate-500 dark:text-[#575c62] shrink-0">
                    <span class="font-mono">{entry.ipAddress}</span>
                    <span>{new Date(entry.createdAt).toLocaleString()}</span>
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        </div>

        <div class="shadow-box big-padding xl:col-span-5">
          <div class="flex items-center justify-between mb-4">
            <div class="flex items-center gap-2.5">
              <Activity class="h-5 w-5 text-[#74c2ff]" />
              <h2>Live Engine Events</h2>
            </div>
            <span class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
              {appStore.sseConnected ? "SSE Connected" : "Reconnecting"}
            </span>
          </div>
          {#if appStore.recentEvents.length === 0}
            <p class="py-8 text-center text-[14px] text-slate-500 dark:text-[#575c62]">
              Listening for real-time Docker Engine events...
            </p>
          {:else}
            <div class="flex flex-col gap-1.5 max-h-96 overflow-y-auto">
              {#each appStore.recentEvents as evt, idx (idx)}
                <div class="flex items-center justify-between rounded-lg bg-slate-50 dark:bg-[#070a10] px-3 py-2 text-[13px]">
                  <div class="flex items-center gap-2 min-w-0">
                    <span class="font-mono text-[#74c2ff]">{evt.type}.{evt.action}</span>
                    <span class="truncate text-slate-700 dark:text-[#f0f6fc]">
                      {evt.actorName || evt.actorId.slice(0, 12)}
                    </span>
                  </div>
                  <span class="font-mono text-[12px] text-slate-500 dark:text-[#575c62] shrink-0 ml-2">
                    {new Date(evt.time).toLocaleTimeString()}
                  </span>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      </div>
    </div>
  {/if}
</div>

<CVEFindingModal
  report={selectedReport}
  envId={appStore.envId}
  onclose={() => (selectedReport = null)}
/>
