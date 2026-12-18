<script lang="ts">
  import { onMount } from "svelte";
  import { slide } from "svelte/transition";
  import {
    Settings,
    Server,
    Clock,
    RefreshCw,
    Fingerprint,
    KeyRound,
    Trash2,
    Copy,
    Check,
    Plus,
    ShieldCheck,
    Download,
    Pencil,
    Plug,
    Terminal as TerminalIcon,
    X,
    Info,
    CloudDownload,
    AlertTriangle,
    ChevronDown,
  } from "lucide-svelte";
  import {
    api,
    formatBytes,
    type APITokenRecord,
    type EnvironmentProbeResult,
    type EnvironmentStatus,
    type PasskeyRecord,
    type ScannerStatus,
    type Stack,
  } from "../lib/api/client";
  import { isPasskeySupported, registerPasskey } from "../lib/api/webauthn";
  import { appStore } from "../lib/stores/app.svelte";
  import OperationTerminal from "../lib/components/OperationTerminal.svelte";

  // Environments / Multi-Host management
  let envRefreshing = $state(false);
  let showEnvForm = $state(false);
  let editingEnv = $state<EnvironmentStatus | null>(null);
  let addHostMode = $state<"agent" | "existing">("agent");
  let envName = $state("");
  let envEndpoint = $state("");
  let envToken = $state("");
  let envAgentStacksDir = $state("/opt/stacks");
  let envAgentPort = $state("5002");
  let envPublicHost = $state("");
  let envTlsSkip = $state(false);
  let showAdvancedEnv = $state(false);
  let envSaving = $state(false);
  let envTesting = $state(false);
  let testingEnvId = $state<string | null>(null);
  let envTestResult = $state<EnvironmentProbeResult | null>(null);
  let envNotice = $state("");
  let envError = $state("");
  let generatedAgentToken = $state(generateRandomToken());
  let copiedSnippet = $state(false);

  // Scheduler settings
  let updateCheckEnabled = $state(true);
  let updateCheckTime = $state("02:00");
  let lastUpdateCheckAt = $state("");
  let stacksDir = $state("/opt/stacks");
  let saving = $state(false);
  let checkingNow = $state(false);
  let notice = $state("");
  let errorMsg = $state("");

  // Passkeys
  let passkeys = $state<PasskeyRecord[]>([]);
  let passkeyName = $state("");
  let registeringPasskey = $state(false);
  let passkeyNotice = $state("");
  let passkeyError = $state("");
  const passkeySupported = isPasskeySupported();

  // Personal API Tokens
  let tokens = $state<APITokenRecord[]>([]);
  let tokenName = $state("");
  let tokenExpiryDays = $state(0);
  let creatingToken = $state(false);
  let newlyCreatedToken = $state("");
  let copied = $state(false);
  let tokenError = $state("");

  // Vulnerability Scanner & Safe-Pull Policy (per-host when >1 host exists)
  let policyEnvId = $state(appStore.envId || "local");
  let scannerEngine = $state<"grype" | "trivy">("grype");
  let safePullEnabled = $state(false);
  let blockRegressionsOnly = $state(true);
  let maxCritical = $state("0");
  let maxHigh = $state("");
  let scannerStatus = $state<ScannerStatus | null>(null);
  let savingPolicy = $state(false);
  let policyNotice = $state("");
  let policyError = $state("");
  let scannerPullOp = $state<{ id: string; envId: string; label: string } | null>(null);

  // About & Self-Update (local Primary instance)
  let localSelfStack = $state<Stack | null>(null);
  let selfUpgradeOp = $state<{ id: string; label: string } | null>(null);
  let upgradingSelf = $state(false);
  let selfUpgradeError = $state("");

  const localBuild = $derived(appStore.localBuild ?? appStore.overview?.build ?? null);
  const canSelfUpgrade = $derived(
    Boolean(localBuild?.isContainer && localSelfStack?.isManaged),
  );

  function generateRandomToken(): string {
    const bytes = new Uint8Array(24);
    if (typeof crypto !== "undefined" && crypto.getRandomValues) {
      crypto.getRandomValues(bytes);
    } else {
      for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    }
    return (
      "dka_" +
      Array.from(bytes)
        .map((b) => b.toString(16).padStart(2, "0"))
        .join("")
    );
  }

  const normalizedAgentStacksDir = $derived.by(() => {
    const trimmed = envAgentStacksDir.trim().replace(/\/+$/, "");
    return trimmed || "/opt/stacks";
  });

  const normalizedAgentPort = $derived.by(() => {
    const p = parseInt(envAgentPort.trim(), 10);
    return Number.isFinite(p) && p > 0 && p <= 65535 ? String(p) : "5002";
  });

  const agentComposeSnippet = $derived(
    `services:\n  docking-agent:\n    image: ghcr.io/rahbut/docking:latest\n    container_name: docking-agent\n    restart: unless-stopped\n    ports:\n      - "${normalizedAgentPort}:5002"\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n      - ./data:/app/data\n      - ${normalizedAgentStacksDir}:${normalizedAgentStacksDir}\n    environment:\n      - DOCKING_STACKS_DIR=${normalizedAgentStacksDir}\n      - DOCKING_AGENT_TOKEN=${generatedAgentToken}\n`,
  );

  const effectiveFormToken = $derived(
    !editingEnv && addHostMode === "agent" ? generatedAgentToken : envToken.trim(),
  );

  async function loadSecurityFor(targetEnv: string) {
    policyError = "";
    try {
      const sec = await api.securityStatus(targetEnv);
      if (targetEnv !== policyEnvId) return;
      const pol = sec.policy;
      scannerStatus = sec.scanner;
      scannerEngine = pol.scannerEngine;
      safePullEnabled = pol.safePullEnabled;
      blockRegressionsOnly = pol.blockRegressionsOnly ?? true;
      maxCritical = pol.maxCritical >= 0 ? String(pol.maxCritical) : "";
      maxHigh = pol.maxHigh >= 0 ? String(pol.maxHigh) : "";
      if (targetEnv === appStore.envId) {
        appStore.safePullEnabled = pol.safePullEnabled;
        appStore.scannerEngine = pol.scannerEngine;
      }
    } catch (err) {
      scannerStatus = null;
      policyError = err instanceof Error ? err.message : "Failed to load security policy for host";
    }
  }

  async function loadAll() {
    const [sRes, pRes, tRes, ovRes, stRes] = await Promise.allSettled([
      api.getSettings(),
      api.listPasskeys(),
      api.listTokens(),
      api.overview("local"),
      api.listStacks("local"),
      appStore.loadEnvironments(false),
    ]);
    if (sRes.status === "fulfilled") {
      updateCheckEnabled = sRes.value.updateCheckEnabled;
      updateCheckTime = sRes.value.updateCheckTime || "02:00";
      lastUpdateCheckAt = sRes.value.lastUpdateCheckAt || "";
      stacksDir = sRes.value.stacksDir || "/opt/stacks";
    }
    if (pRes.status === "fulfilled") {
      passkeys = pRes.value.passkeys ?? [];
      appStore.hasPasskeys = passkeys.length > 0;
    }
    if (tRes.status === "fulfilled") {
      tokens = tRes.value.tokens ?? [];
    }
    let selfName = appStore.localBuild?.selfStackName || "docking";
    if (ovRes.status === "fulfilled" && ovRes.value.build) {
      appStore.localBuild = ovRes.value.build;
      selfName = ovRes.value.build.selfStackName || selfName;
    }
    if (stRes.status === "fulfilled") {
      const stacksList = stRes.value.stacks ?? [];
      localSelfStack = stacksList.find((st) => st.name === selfName) ?? null;
    }
    await loadSecurityFor(policyEnvId);
  }

  async function handleUpgradeDocking() {
    if (!localSelfStack || upgradingSelf || appStore.selfRestarting) return;
    selfUpgradeError = "";
    upgradingSelf = true;
    try {
      const res = await api.runStackAction(localSelfStack.name, "update", "local");
      selfUpgradeOp = { id: res.operationId, label: `self-update · ${localSelfStack.name}` };
    } catch (err) {
      selfUpgradeError = err instanceof Error ? err.message : "Failed to start self-update";
      upgradingSelf = false;
    }
  }

  function openAddEnvForm() {
    editingEnv = null;
    addHostMode = "agent";
    generatedAgentToken = generateRandomToken();
    copiedSnippet = false;
    envName = "";
    envEndpoint = "";
    envToken = "";
    envAgentStacksDir = "/opt/stacks";
    envAgentPort = "5002";
    envPublicHost = "";
    envTlsSkip = false;
    showAdvancedEnv = false;
    envTestResult = null;
    envError = "";
    envNotice = "";
    showEnvForm = true;
  }

  function openEditEnvForm(env: EnvironmentStatus) {
    editingEnv = env;
    envName = env.name;
    envEndpoint = env.endpoint;
    envToken = "";
    envPublicHost = env.publicHost || "";
    envTlsSkip = env.tlsSkipVerify;
    showAdvancedEnv = false;
    envTestResult = null;
    envError = "";
    envNotice = "";
    showEnvForm = true;
  }

  function closeEnvForm() {
    showEnvForm = false;
    editingEnv = null;
    envTestResult = null;
    envError = "";
  }

  async function handleTestFormConnection() {
    if (!envEndpoint.trim()) {
      envError = `Enter an endpoint URL first (e.g. http://192.168.1.50:${normalizedAgentPort}).`;
      return;
    }
    envTesting = true;
    envError = "";
    envTestResult = null;
    try {
      envTestResult = await api.testNewEnvironment({
        id: editingEnv?.id,
        endpoint: envEndpoint.trim(),
        apiToken: effectiveFormToken || undefined,
        tlsSkipVerify: envTlsSkip,
      });
    } catch (err) {
      envError = err instanceof Error ? err.message : "Connection test failed";
    } finally {
      envTesting = false;
    }
  }

  async function handleSaveEnvironment(e: SubmitEvent) {
    e.preventDefault();
    envSaving = true;
    envError = "";
    envNotice = "";
    try {
      const wasSingleHost = !appStore.hasMultipleHosts;
      if (editingEnv) {
        await api.updateEnvironment(editingEnv.id, {
          name: envName.trim(),
          endpoint: editingEnv.kind === "remote" ? envEndpoint.trim() : undefined,
          apiToken: editingEnv.kind === "remote" && envToken.trim() ? envToken.trim() : undefined,
          publicHost: envPublicHost.trim(),
          tlsSkipVerify: editingEnv.kind === "remote" ? envTlsSkip : undefined,
        });
        envNotice = `Updated host "${envName.trim()}".`;
      } else {
        const res = await api.createEnvironment({
          name: envName.trim(),
          endpoint: envEndpoint.trim(),
          apiToken: effectiveFormToken,
          publicHost: envPublicHost.trim(),
          stacksDir: addHostMode === "agent" ? normalizedAgentStacksDir : undefined,
          tlsSkipVerify: envTlsSkip,
        });
        envNotice = res.environment.connected
          ? `Connected and added host "${res.environment.name}" (Docker v${res.environment.dockerVersion || "?"}).`
          : `Added host "${res.environment.name}" (currently offline: ${res.environment.error || "unreachable"}).`;
      }
      closeEnvForm();
      await appStore.loadEnvironments(wasSingleHost);
      if (appStore.hasMultipleHosts) {
        await appStore.refreshFleet();
      }
    } catch (err) {
      envError = err instanceof Error ? err.message : "Failed to save host";
    } finally {
      envSaving = false;
    }
  }

  async function handleTestExistingEnv(env: EnvironmentStatus) {
    testingEnvId = env.id;
    envError = "";
    envNotice = "";
    try {
      const res = await api.testEnvironment(env.id);
      if (res.connected) {
        envNotice = `${appStore.envDisplayName(env.id)}: connected (${res.latencyMs}ms · Docker v${res.dockerVersion || "?"} · Docking ${res.dockingVersion || "dev"}).`;
        if (res.stacksMountIssue) {
          envError = `${appStore.envDisplayName(env.id)}: ${res.stacksMountIssue.message}`;
        }
      } else {
        envError = `${appStore.envDisplayName(env.id)}: ${res.error || "unreachable"}`;
      }
      await appStore.loadEnvironments(false);
    } catch (err) {
      envError = err instanceof Error ? err.message : "Connection test failed";
    } finally {
      testingEnvId = null;
    }
  }

  async function handleDeleteEnv(env: EnvironmentStatus) {
    const ok = await appStore.confirm({
      title: "Remove remote host",
      message: `Remove "${env.name}" from Docking? Containers and stacks on that host will not be touched.`,
      confirmLabel: "Remove Host",
      tone: "danger",
    });
    if (!ok) return;
    envError = "";
    envNotice = "";
    try {
      await api.deleteEnvironment(env.id);
      envNotice = `Removed host "${env.name}".`;
      if (policyEnvId === env.id) {
        policyEnvId = "local";
      }
      await appStore.loadEnvironments(false);
      if (appStore.hasMultipleHosts) {
        await appStore.refreshFleet();
      }
    } catch (err) {
      envError = err instanceof Error ? err.message : "Failed to remove host";
    }
  }

  async function refreshEnvs() {
    envRefreshing = true;
    try {
      await appStore.loadEnvironments(false);
      if (appStore.hasMultipleHosts) {
        await appStore.refreshFleet();
      }
    } finally {
      envRefreshing = false;
    }
  }

  async function copyToClipboard(text: string): Promise<boolean> {
    if (window.isSecureContext && navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch {
        // fall through to execCommand fallback
      }
    }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "0";
    ta.style.left = "-9999px";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.focus({ preventScroll: true });
    ta.select();
    ta.setSelectionRange(0, text.length);
    try {
      return document.execCommand("copy");
    } catch {
      return false;
    } finally {
      document.body.removeChild(ta);
    }
  }

  async function copyAgentSnippet() {
    if (await copyToClipboard(agentComposeSnippet)) {
      envError = "";
      copiedSnippet = true;
      setTimeout(() => (copiedSnippet = false), 2000);
    } else {
      envError = window.isSecureContext
        ? "Could not copy automatically — select the compose.yaml text and copy it manually."
        : "Browser blocked clipboard access over plain HTTP (requires HTTPS or localhost) — select the compose.yaml text and copy it manually.";
    }
  }

  async function handleSavePolicy(e: SubmitEvent) {
    e.preventDefault();
    savingPolicy = true;
    policyNotice = "";
    policyError = "";
    try {
      const res = await api.updateSecurityPolicy(
        {
          scannerEngine,
          safePullEnabled,
          blockRegressionsOnly,
          maxCritical: maxCritical.trim() === "" ? -1 : Math.max(0, parseInt(maxCritical, 10) || 0),
          maxHigh: maxHigh.trim() === "" ? -1 : Math.max(0, parseInt(maxHigh, 10) || 0),
        },
        policyEnvId,
      );
      scannerStatus = res.scanner;
      if (policyEnvId === appStore.envId) {
        appStore.safePullEnabled = res.policy.safePullEnabled;
        appStore.scannerEngine = res.policy.scannerEngine;
      }
      const hostSuffix = appStore.hasMultipleHosts
        ? ` on ${appStore.envDisplayName(policyEnvId)}`
        : "";
      policyNotice = res.policy.safePullEnabled
        ? `Safe-Pull active (${res.policy.scannerEngine})${hostSuffix}. Stack Update buttons now scan before deploying.`
        : `Scanner & Safe-Pull preferences saved${hostSuffix}.`;
    } catch (err) {
      policyError = err instanceof Error ? err.message : "Failed to save security policy";
    } finally {
      savingPolicy = false;
    }
  }

  async function handlePullScanner() {
    policyError = "";
    try {
      const res = await api.pullScannerImage(scannerEngine, policyEnvId);
      scannerPullOp = {
        id: res.operationId,
        envId: policyEnvId,
        label: `pull scanner · ${scannerEngine}${appStore.hasMultipleHosts ? ` (${appStore.envDisplayName(policyEnvId)})` : ""}`,
      };
    } catch (err) {
      policyError = err instanceof Error ? err.message : "Failed to pull scanner image";
    }
  }

  onMount(() => {
    void loadAll();
  });

  async function handleSaveSchedule(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    errorMsg = "";
    notice = "";
    try {
      const s = await api.updateSettings({
        updateCheckEnabled,
        updateCheckTime,
      });
      updateCheckEnabled = s.updateCheckEnabled;
      updateCheckTime = s.updateCheckTime;
      lastUpdateCheckAt = s.lastUpdateCheckAt || "";
      notice = updateCheckEnabled
        ? `Scheduled daily update checks at ${updateCheckTime} local time${appStore.hasMultipleHosts ? " across all online hosts" : ""}.`
        : "Automatic update checks disabled.";
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to save settings";
    } finally {
      saving = false;
    }
  }

  async function handleCheckNow() {
    checkingNow = true;
    errorMsg = "";
    notice = "";
    try {
      if (appStore.hasMultipleHosts) {
        const res = await api.fleetCheckAllUpdates();
        await loadAll();
        await appStore.refreshAll();
        notice = `Checked ${res.checked} managed stacks across ${res.hostsChecked} hosts · ${res.updatesFound} with updates available.`;
      } else {
        const res = await api.checkAllStackUpdates(appStore.envId);
        await loadAll();
        await appStore.refreshAll();
        notice = `Checked ${res.checked} managed stacks · ${res.updatesFound} with updates available.`;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Update check failed";
    } finally {
      checkingNow = false;
    }
  }

  async function handleRegisterPasskey(e: SubmitEvent) {
    e.preventDefault();
    passkeyError = "";
    passkeyNotice = "";
    registeringPasskey = true;
    try {
      const label = passkeyName.trim() || "Passkey";
      await registerPasskey(label);
      passkeyName = "";
      passkeyNotice = `Registered passkey "${label}".`;
      await loadAll();
    } catch (err) {
      passkeyError = err instanceof Error ? err.message : "Passkey registration failed";
    } finally {
      registeringPasskey = false;
    }
  }

  async function handleDeletePasskey(pk: PasskeyRecord) {
    const ok = await appStore.confirm({
      title: "Remove passkey",
      message: `Remove passkey "${pk.name}"? You will no longer be able to sign in with it.`,
      confirmLabel: "Remove Passkey",
      tone: "danger",
    });
    if (!ok) return;
    passkeyError = "";
    try {
      await api.deletePasskey(pk.id);
      await loadAll();
    } catch (err) {
      passkeyError = err instanceof Error ? err.message : "Failed to remove passkey";
    }
  }

  async function handleCreateToken(e: SubmitEvent) {
    e.preventDefault();
    if (!tokenName.trim()) return;
    creatingToken = true;
    tokenError = "";
    newlyCreatedToken = "";
    copied = false;
    try {
      const res = await api.createToken(tokenName.trim(), Number(tokenExpiryDays) || 0);
      newlyCreatedToken = res.token;
      tokenName = "";
      tokenExpiryDays = 0;
      await loadAll();
    } catch (err) {
      tokenError = err instanceof Error ? err.message : "Failed to create token";
    } finally {
      creatingToken = false;
    }
  }

  async function handleRevokeToken(tok: APITokenRecord) {
    const ok = await appStore.confirm({
      title: "Revoke API token",
      message: `Revoke API token "${tok.name}"? Any integration using it will lose access immediately.`,
      confirmLabel: "Revoke Token",
      tone: "danger",
    });
    if (!ok) return;
    tokenError = "";
    try {
      await api.deleteToken(tok.id);
      await loadAll();
    } catch (err) {
      tokenError = err instanceof Error ? err.message : "Failed to revoke token";
    }
  }

  async function copyToken() {
    if (!newlyCreatedToken) return;
    if (await copyToClipboard(newlyCreatedToken)) {
      tokenError = "";
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } else {
      tokenError = window.isSecureContext
        ? "Could not copy automatically — select the token and copy it manually."
        : "Browser blocked clipboard access over plain HTTP (requires HTTPS or localhost) — select the token and copy it manually.";
    }
  }
</script>

<div class="flex flex-col gap-6">
  <div>
    <h1>Settings</h1>
    <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
      Hosts &amp; environments, appearance, scheduled update checks, Passkeys, personal API tokens, and Safe-Pull policies.
    </p>
  </div>

  <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
    <!-- Environments / Multi-Host Management -->
    <div class="shadow-box big-padding flex flex-col gap-4 lg:col-span-2">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2.5">
          <Server class="h-5 w-5 text-[#86e6a9]" />
          <div>
            <h2>Environments (Hosts)</h2>
            <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
              Connect additional Docker hosts running Docking (peer mode with a personal API token, or headless agent mode via <code class="font-mono">DOCKING_AGENT_TOKEN</code>).
            </p>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="btn btn-normal btn-sm px-2!"
            title="Refresh host status"
            onclick={refreshEnvs}
            disabled={envRefreshing}
          >
            <RefreshCw class="h-3.5 w-3.5 {envRefreshing ? 'animate-spin' : ''}" />
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            onclick={openAddEnvForm}
          >
            <Plus class="h-3.5 w-3.5" />
            Add Host
          </button>
        </div>
      </div>

      <!-- Add / Edit Host Onboarding Card -->
      {#if showEnvForm}
        <form
          transition:slide={{ duration: 180 }}
          class="inset-surface p-4 flex flex-col gap-4 border border-[#74c2ff]/35"
          onsubmit={handleSaveEnvironment}
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="font-semibold text-[15px] text-slate-900 dark:text-[#f0f6fc]">
              {editingEnv ? `Edit Host · ${editingEnv.name}` : "Add Remote Docker Host"}
            </div>
            <button type="button" class="btn btn-normal btn-sm px-2!" onclick={closeEnvForm}>
              <X class="h-3.5 w-3.5" />
            </button>
          </div>

          {#if !editingEnv}
            <div class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                class="pill-tab {addHostMode === 'agent' ? 'active' : ''}"
                onclick={() => {
                  addHostMode = "agent";
                  envTestResult = null;
                  envError = "";
                }}
              >
                <TerminalIcon class="h-3.5 w-3.5 inline mr-1.5" />
                Deploy New Agent
              </button>
              <button
                type="button"
                class="pill-tab {addHostMode === 'existing' ? 'active' : ''}"
                onclick={() => {
                  addHostMode = "existing";
                  envTestResult = null;
                  envError = "";
                }}
              >
                <Plug class="h-3.5 w-3.5 inline mr-1.5" />
                Connect Existing Host
              </button>
            </div>
          {/if}

          {#if !editingEnv && addHostMode === "agent"}
            <!-- Step 1: Host details & matching stacks directory -->
            <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-name">Display Name</label>
                <input
                  id="env-name"
                  bind:value={envName}
                  placeholder="e.g. Home NAS, Proxmox-02"
                  class="input-field text-[14px]!"
                  required
                />
              </div>

              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-endpoint">
                  Docking Endpoint URL
                </label>
                <input
                  id="env-endpoint"
                  bind:value={envEndpoint}
                  placeholder="http://192.168.1.50:{normalizedAgentPort}"
                  class="input-field font-mono text-[13.5px]!"
                  required
                />
              </div>

              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-stacks-dir">
                  Stacks Directory on Remote Host
                </label>
                <input
                  id="env-stacks-dir"
                  bind:value={envAgentStacksDir}
                  placeholder="/opt/stacks or /srv/docker"
                  class="input-field font-mono text-[13.5px]!"
                />
                <p class="mt-1 text-[12px] text-slate-500 dark:text-[#575c62]">
                  Mounted 1:1 into the agent container so relative Compose volumes resolve on the host.
                </p>
              </div>

              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-agent-port">
                  Agent Port
                </label>
                <input
                  id="env-agent-port"
                  bind:value={envAgentPort}
                  placeholder="5002"
                  inputmode="numeric"
                  class="input-field font-mono text-[13.5px]!"
                />
                <p class="mt-1 text-[12px] text-slate-500 dark:text-[#575c62]">
                  Host port mapped to container port <code class="font-mono">5002</code>.
                </p>
              </div>
            </div>

            <!-- Step 2: Live-generated compose.yaml with carried-forward token -->
            <div class="rounded-xl border border-slate-200/80 dark:border-[#1d2634] bg-slate-50/70 dark:bg-[#0b0f17] p-3.5 flex flex-col gap-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[13.5px] font-medium text-slate-900 dark:text-[#f0f6fc]">
                  Agent <code class="font-mono">compose.yaml</code>
                </span>
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    class="btn btn-normal btn-sm"
                    onclick={() => {
                      generatedAgentToken = generateRandomToken();
                      copiedSnippet = false;
                      envTestResult = null;
                    }}
                  >
                    Regenerate Token
                  </button>
                  <button
                    type="button"
                    class="btn btn-primary btn-sm"
                    onclick={copyAgentSnippet}
                  >
                    {#if copiedSnippet}
                      <Check class="h-3.5 w-3.5" />
                      Copied
                    {:else}
                      <Copy class="h-3.5 w-3.5" />
                      Copy compose.yaml
                    {/if}
                  </button>
                </div>
              </div>

              <pre class="overflow-x-auto rounded-lg bg-[#070a10] p-3 font-mono text-[12.5px] leading-relaxed text-[#d0d7de]">{agentComposeSnippet}</pre>

              <p class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
                Save as <code class="font-mono">compose.yaml</code> on the remote host and run <code class="font-mono">docker compose up -d</code>, then click <strong>Test Connection</strong> or <strong>Add Host</strong> below. Headless agents disable UI login automatically.
              </p>
            </div>

            <!-- Optional Advanced Settings -->
            <div>
              <button
                type="button"
                class="inline-flex items-center gap-1.5 text-[13px] font-medium text-slate-500 hover:text-slate-700 dark:text-[#8b949e] dark:hover:text-[#f0f6fc]"
                onclick={() => (showAdvancedEnv = !showAdvancedEnv)}
              >
                <ChevronDown class="h-3.5 w-3.5 transition-transform {showAdvancedEnv ? 'rotate-180' : ''}" />
                Advanced options (public hostname, TLS)
              </button>
              {#if showAdvancedEnv}
                <div transition:slide={{ duration: 150 }} class="mt-3 flex flex-col gap-3">
                  <div>
                    <label class="block text-[13px] font-medium mb-1" for="env-pubhost">
                      Public Hostname / IP <span class="text-slate-400 font-normal">(optional, for :port pills)</span>
                    </label>
                    <input
                      id="env-pubhost"
                      bind:value={envPublicHost}
                      placeholder="Defaults to endpoint hostname"
                      class="input-field font-mono text-[13.5px]!"
                    />
                  </div>
                  <label class="flex items-center gap-2 text-[13.5px] cursor-pointer w-fit">
                    <input type="checkbox" bind:checked={envTlsSkip} class="h-4 w-4" />
                    <span>Skip TLS certificate verification (for self-signed LAN HTTPS certs)</span>
                  </label>
                </div>
              {/if}
            </div>
          {:else}
            <!-- Existing Host / Edit Form -->
            <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-name">Display Name</label>
                <input
                  id="env-name"
                  bind:value={envName}
                  placeholder="e.g. Home NAS, Proxmox-02"
                  class="input-field text-[14px]!"
                  required
                />
              </div>

              {#if !editingEnv || editingEnv.kind === "remote"}
                <div>
                  <label class="block text-[13px] font-medium mb-1" for="env-endpoint">
                    Docking Endpoint URL
                  </label>
                  <input
                    id="env-endpoint"
                    bind:value={envEndpoint}
                    placeholder="http://192.168.1.50:5002"
                    class="input-field font-mono text-[13.5px]!"
                    required
                  />
                </div>

                <div>
                  <label class="block text-[13px] font-medium mb-1" for="env-token">
                    API Token or <code class="font-mono">DOCKING_AGENT_TOKEN</code>
                  </label>
                  <input
                    id="env-token"
                    type="password"
                    bind:value={envToken}
                    placeholder={editingEnv ? "Leave blank to keep existing token" : "dka_... or dk_..."}
                    class="input-field font-mono text-[13.5px]!"
                    required={!editingEnv}
                  />
                </div>
              {/if}

              <div>
                <label class="block text-[13px] font-medium mb-1" for="env-pubhost">
                  Public Hostname / IP <span class="text-slate-400 font-normal">(optional, for :port pills)</span>
                </label>
                <input
                  id="env-pubhost"
                  bind:value={envPublicHost}
                  placeholder={editingEnv?.kind === "local"
                    ? "Defaults to browser hostname"
                    : "Defaults to endpoint hostname"}
                  class="input-field font-mono text-[13.5px]!"
                />
              </div>
            </div>

            {#if !editingEnv || editingEnv.kind === "remote"}
              <label class="flex items-center gap-2 text-[13.5px] cursor-pointer w-fit">
                <input type="checkbox" bind:checked={envTlsSkip} class="h-4 w-4" />
                <span>Skip TLS certificate verification (for self-signed LAN HTTPS certs)</span>
              </label>
            {/if}
          {/if}

          {#if envTestResult}
            <div
              class="rounded-xl border px-3.5 py-2.5 text-[13.5px] flex flex-col gap-2 {envTestResult.connected
                ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                : 'border-rose-500/35 bg-rose-500/10 text-rose-700 dark:text-rose-300'}"
            >
              <div>
                {#if envTestResult.connected}
                  Connected to <strong>{envTestResult.hostName || "remote host"}</strong>
                  ({envTestResult.latencyMs}ms · Docker v{envTestResult.dockerVersion || "?"} · Docking {envTestResult.dockingVersion || "dev"}{#if envTestResult.stacksDir} · <span class="font-mono">{envTestResult.stacksDir}</span>{/if})
                {:else}
                  Connection failed: {envTestResult.error || "unreachable"}
                {/if}
              </div>
              {#if envTestResult.connected && envTestResult.stacksMountIssue}
                <div class="rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-2 text-[13px] text-amber-900 dark:text-amber-200 flex items-start gap-2">
                  <AlertTriangle class="h-4 w-4 text-amber-500 dark:text-[#f8a306] shrink-0 mt-0.5" />
                  <span>{envTestResult.stacksMountIssue.message}</span>
                </div>
              {/if}
            </div>
          {/if}

          <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
            {#if !editingEnv || editingEnv.kind === "remote"}
              <button
                type="button"
                class="btn btn-normal btn-sm"
                onclick={handleTestFormConnection}
                disabled={envTesting}
              >
                <Plug class="h-3.5 w-3.5" />
                {envTesting ? "Testing..." : "Test Connection"}
              </button>
            {:else}
              <div></div>
            {/if}

            <div class="flex items-center gap-2">
              <button type="button" class="btn btn-normal btn-sm" onclick={closeEnvForm}>
                Cancel
              </button>
              <button type="submit" class="btn btn-primary btn-sm" disabled={envSaving}>
                {envSaving ? "Saving..." : editingEnv ? "Save Changes" : "Add Host"}
              </button>
            </div>
          </div>
        </form>
      {/if}

      {#if envNotice}
        <div class="text-[13.5px] text-emerald-400">{envNotice}</div>
      {/if}
      {#if envError}
        <div class="text-[13.5px] text-rose-400">{envError}</div>
      {/if}

      <!-- Configured Hosts List -->
      <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60">
        {#each appStore.environments as env (env.id)}
          <div class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-1 last:pb-1">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <span
                  class="h-2.5 w-2.5 rounded-full shrink-0 {env.connected
                    ? 'bg-emerald-400'
                    : 'bg-rose-400'}"
                ></span>
                <span class="font-semibold text-[15px] text-slate-900 dark:text-[#f0f6fc]">
                  {appStore.envDisplayName(env.id)}
                </span>
                <span class="rounded-md bg-slate-100 dark:bg-[#161b22] px-1.5 py-0.5 text-[11.5px] font-mono text-slate-500">
                  {env.kind}
                </span>
                {#if env.dockerVersion}
                  <span class="text-[12.5px] font-mono text-slate-500 dark:text-[#575c62]">
                    Docker v{env.dockerVersion}
                  </span>
                {/if}
                {#if env.dockingVersion}
                  <span class="text-[12.5px] font-mono text-slate-500 dark:text-[#575c62]">
                    · Docking {env.dockingVersion}
                  </span>
                {/if}
                {#if env.kind === "remote" && env.connected && env.latencyMs !== undefined}
                  <span class="text-[12px] font-mono text-emerald-400/80">
                    · {env.latencyMs}ms
                  </span>
                {/if}
                {#if env.stacksMountIssue}
                  <span
                    class="inline-flex items-center gap-1 rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 text-[11.5px] font-medium text-amber-700 dark:text-amber-300"
                    title={env.stacksMountIssue.message}
                  >
                    <AlertTriangle class="h-3 w-3" />
                    Mount mismatch
                  </span>
                {/if}
              </div>

              <div class="mt-0.5 flex flex-wrap items-center gap-2 text-[12.5px] font-mono text-slate-500 dark:text-[#575c62]">
                <span>{env.endpoint}</span>
                {#if env.effectivePublicHost}
                  <span>· ports → {env.effectivePublicHost}</span>
                {/if}
                {#if !env.connected && env.error}
                  <span class="text-rose-400 font-sans">· {env.error}</span>
                {/if}
              </div>
              {#if env.stacksMountIssue}
                <div class="mt-1 text-[12.5px] text-amber-700 dark:text-amber-300">
                  {env.stacksMountIssue.message}
                </div>
              {/if}
            </div>

            <div class="flex items-center gap-1.5 shrink-0">
              {#if env.kind === "remote"}
                <button
                  type="button"
                  class="btn btn-normal btn-sm"
                  onclick={() => handleTestExistingEnv(env)}
                  disabled={testingEnvId === env.id}
                >
                  <Plug class="h-3.5 w-3.5" />
                  {testingEnvId === env.id ? "Testing..." : "Test"}
                </button>
              {/if}
              <button
                type="button"
                class="btn btn-normal btn-sm px-2!"
                title="Edit host"
                onclick={() => openEditEnvForm(env)}
              >
                <Pencil class="h-3.5 w-3.5" />
              </button>
              {#if env.kind === "remote"}
                <button
                  type="button"
                  class="btn btn-normal btn-sm px-2!"
                  title="Remove host"
                  onclick={() => handleDeleteEnv(env)}
                >
                  <Trash2 class="h-3.5 w-3.5 text-rose-400" />
                </button>
              {/if}
            </div>
          </div>
        {/each}
      </div>

      <!-- Local Host System Specs Footer -->
      {#if appStore.overview?.host.connected}
        <dl class="grid grid-cols-2 md:grid-cols-4 gap-4 border-t border-slate-100 dark:border-[#1d2634]/70 pt-4 text-[13.5px]">
          <div>
            <dt class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Active Host OS</dt>
            <dd class="text-slate-900 dark:text-[#f0f6fc]">{appStore.overview.host.operatingSystem}</dd>
          </div>
          <div>
            <dt class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Stacks Directory</dt>
            <dd class="font-mono text-slate-900 dark:text-[#f0f6fc]">{stacksDir}</dd>
          </div>
          <div>
            <dt class="text-[12.5px] text-slate-500 dark:text-[#575c62]">Compute Capacity</dt>
            <dd class="font-mono text-slate-900 dark:text-[#f0f6fc]">
              {appStore.overview.host.cpus} vCPU · {formatBytes(appStore.overview.host.memoryBytes)}
            </dd>
          </div>
          {#if appStore.overview.host.diskTotalBytes}
            <div>
              <dt class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
                Disk ({appStore.overview.host.diskPath || "/"})
              </dt>
              <dd class="font-mono text-slate-900 dark:text-[#f0f6fc]">
                {formatBytes(appStore.overview.host.diskUsedBytes ?? 0)} / {formatBytes(appStore.overview.host.diskTotalBytes)}
                ({(appStore.overview.host.diskUsedPct ?? 0).toFixed(0)}%)
              </dd>
            </div>
          {/if}
        </dl>
      {/if}
    </div>

    <!-- Appearance -->
    <div class="shadow-box big-padding flex flex-col gap-5">
      <div class="flex items-center gap-2.5">
        <Settings class="h-5 w-5 text-[#74c2ff]" />
        <h2>Appearance</h2>
      </div>
      <div class="flex items-center justify-between">
        <div>
          <div class="font-medium text-slate-900 dark:text-[#f0f6fc]">Theme</div>
          <div class="text-[13.5px] text-slate-500 dark:text-[#575c62]">
            Calm Dark (default) or soft Light theme.
          </div>
        </div>
        <div class="flex items-center gap-2">
          <button
            class="pill-tab {appStore.theme === 'dark' ? 'active' : ''}"
            onclick={() => appStore.setTheme("dark")}
          >
            Dark
          </button>
          <button
            class="pill-tab {appStore.theme === 'light' ? 'active' : ''}"
            onclick={() => appStore.setTheme("light")}
          >
            Light
          </button>
        </div>
      </div>
    </div>

    <!-- Scheduled Image Update Checks -->
    <div class="shadow-box big-padding flex flex-col gap-4">
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-2.5">
          <Clock class="h-5 w-5 text-[#f8a306]" />
          <h2>Scheduled Update Checks</h2>
        </div>
        <button
          class="btn btn-normal btn-sm"
          disabled={checkingNow}
          onclick={handleCheckNow}
        >
          <RefreshCw class="h-3.5 w-3.5 {checkingNow ? 'animate-spin' : ''}" />
          {checkingNow ? "Checking..." : appStore.hasMultipleHosts ? "Run All Hosts" : "Run Now"}
        </button>
      </div>

      <form class="flex flex-col gap-4" onsubmit={handleSaveSchedule}>
        <label class="flex items-center justify-between cursor-pointer">
          <div>
            <div class="font-medium text-slate-900 dark:text-[#f0f6fc]">
              Daily Registry Digest Check
            </div>
            <div class="text-[13px] text-slate-500 dark:text-[#575c62]">
              Automatically checks managed stacks{appStore.hasMultipleHosts ? " across all online hosts" : ""} against OCI registries and caches update badges.
            </div>
          </div>
          <input
            type="checkbox"
            bind:checked={updateCheckEnabled}
            class="h-4 w-4 ml-4"
          />
        </label>

        <div class="flex items-end gap-3">
          <div class="flex-1">
            <label class="block text-[13.5px] font-medium mb-1" for="upd-time">
              Daily Run Time (Server Local Time)
            </label>
            <input
              id="upd-time"
              type="time"
              bind:value={updateCheckTime}
              disabled={!updateCheckEnabled}
              class="input-field font-mono w-40!"
            />
          </div>
          <button type="submit" class="btn btn-primary" disabled={saving}>
            {saving ? "Saving..." : "Save Schedule"}
          </button>
        </div>
      </form>

      {#if lastUpdateCheckAt}
        <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
          Last completed check: <span class="font-mono">{new Date(lastUpdateCheckAt).toLocaleString()}</span>
        </div>
      {/if}
      {#if notice}
        <div class="text-[13.5px] text-emerald-400">{notice}</div>
      {/if}
      {#if errorMsg}
        <div class="text-[13.5px] text-rose-400">{errorMsg}</div>
      {/if}
    </div>

    <!-- Passkeys (WebAuthn) -->
    <div class="shadow-box big-padding flex flex-col gap-4">
      <div class="flex items-center gap-2.5">
        <Fingerprint class="h-5 w-5 text-[#74c2ff]" />
        <h2>Passkeys</h2>
      </div>
      <p class="text-[13.5px] text-slate-500 dark:text-[#575c62]">
        Sign in passwordlessly with Touch ID, Face ID, 1Password, or a hardware security key.
      </p>

      {#if !passkeySupported}
        <div class="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-[13px] text-amber-300">
          Passkeys require <span class="font-mono">https://</span> (via your reverse proxy) or <span class="font-mono">http://localhost</span>. Browsers disable WebAuthn on bare LAN IP addresses.
        </div>
      {:else}
        <form class="flex items-center gap-2" onsubmit={handleRegisterPasskey}>
          <input
            bind:value={passkeyName}
            placeholder="Device label (e.g. MacBook Touch ID)"
            class="input-field flex-1 text-[13.5px]!"
          />
          <button type="submit" class="btn btn-primary btn-sm h-10!" disabled={registeringPasskey}>
            <Plus class="h-4 w-4" />
            {registeringPasskey ? "Touch authenticator..." : "Add Passkey"}
          </button>
        </form>
      {/if}

      {#if passkeyNotice}
        <div class="text-[13.5px] text-emerald-400">{passkeyNotice}</div>
      {/if}
      {#if passkeyError}
        <div class="text-[13.5px] text-rose-400">{passkeyError}</div>
      {/if}

      {#if passkeys.length === 0}
        <p class="text-[13.5px] text-slate-500 dark:text-[#575c62] py-2">
          No passkeys registered yet.
        </p>
      {:else}
        <div class="flex flex-col gap-2">
          {#each passkeys as pk (pk.id)}
            <div class="inset-surface px-3.5 py-2.5 flex items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="font-medium text-[14px] text-slate-900 dark:text-[#f0f6fc] truncate">
                  {pk.name}
                </div>
                <div class="text-[12px] text-slate-500 dark:text-[#575c62]">
                  Added {new Date(pk.createdAt).toLocaleDateString()}
                  {#if pk.lastUsedAt}
                    · Last used {new Date(pk.lastUsedAt).toLocaleString()}
                  {/if}
                </div>
              </div>
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Remove passkey"
                onclick={() => handleDeletePasskey(pk)}
              >
                <Trash2 class="h-3.5 w-3.5 text-rose-400" />
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <!-- Personal API Tokens (dk_...) -->
    <div class="shadow-box big-padding flex flex-col gap-4">
      <div class="flex items-center gap-2.5">
        <KeyRound class="h-5 w-5 text-[#86e6a9]" />
        <h2>Personal API Tokens</h2>
      </div>
      <p class="text-[13.5px] text-slate-500 dark:text-[#575c62]">
        Use <code class="font-mono">Authorization: Bearer dk_...</code> for multi-host peering, Homepage/Glance widgets, Home Assistant, or CLI scripts.
      </p>

      <form class="flex flex-wrap items-center gap-2" onsubmit={handleCreateToken}>
        <input
          bind:value={tokenName}
          placeholder="Token name (e.g. primary-docking)"
          class="input-field flex-1 min-w-[160px] text-[13.5px]!"
          required
        />
        <select class="input-field w-auto! text-[13.5px]!" bind:value={tokenExpiryDays}>
          <option value={0}>No expiry</option>
          <option value={30}>30 days</option>
          <option value={90}>90 days</option>
          <option value={365}>1 year</option>
        </select>
        <button type="submit" class="btn btn-primary btn-sm h-10!" disabled={creatingToken}>
          <Plus class="h-4 w-4" />
          Generate
        </button>
      </form>

      {#if newlyCreatedToken}
        <div class="rounded-xl border border-emerald-500/35 bg-emerald-500/10 p-3.5 flex flex-col gap-2">
          <div class="text-[13px] font-medium text-emerald-300">
            Copy this token now — it will not be shown again:
          </div>
          <div class="flex items-center gap-2">
            <code class="flex-1 overflow-x-auto rounded-lg bg-[#070a10] px-3 py-2 font-mono text-[12.5px] text-[#f0f6fc]">
              {newlyCreatedToken}
            </code>
            <button type="button" class="btn btn-normal btn-sm" onclick={copyToken}>
              {#if copied}
                <Check class="h-3.5 w-3.5 text-emerald-400" />
                Copied
              {:else}
                <Copy class="h-3.5 w-3.5" />
                Copy
              {/if}
            </button>
          </div>
        </div>
      {/if}

      {#if tokenError}
        <div class="text-[13.5px] text-rose-400">{tokenError}</div>
      {/if}

      {#if tokens.length === 0}
        <p class="text-[13.5px] text-slate-500 dark:text-[#575c62] py-2">
          No API tokens created yet.
        </p>
      {:else}
        <div class="flex flex-col gap-2">
          {#each tokens as tok (tok.id)}
            <div class="inset-surface px-3.5 py-2.5 flex items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <span class="font-medium text-[14px] text-slate-900 dark:text-[#f0f6fc] truncate">
                    {tok.name}
                  </span>
                  <span class="font-mono text-[12px] text-[#74c2ff]">{tok.tokenPrefix}</span>
                </div>
                <div class="text-[12px] text-slate-500 dark:text-[#575c62]">
                  Created {new Date(tok.createdAt).toLocaleDateString()}
                  {#if tok.expiresAt}
                    · Expires {new Date(tok.expiresAt).toLocaleDateString()}
                  {:else}
                    · Never expires
                  {/if}
                  {#if tok.lastUsedAt}
                    · Used {new Date(tok.lastUsedAt).toLocaleString()}
                  {/if}
                </div>
              </div>
              <button
                class="btn btn-normal btn-sm px-2!"
                title="Revoke token"
                onclick={() => handleRevokeToken(tok)}
              >
                <Trash2 class="h-3.5 w-3.5 text-rose-400" />
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <!-- Vulnerability Scanner & Safe-Pull Policy -->
    <div class="shadow-box big-padding flex flex-col gap-4 lg:col-span-2">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2.5">
          <ShieldCheck class="h-5 w-5 text-[#86e6a9]" />
          <div>
            <h2>Vulnerability Scanner &amp; Safe-Pull Policy</h2>
            <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
              Runs ephemeral scanner containers and caches CVE results by image digest.
            </p>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          {#if appStore.hasMultipleHosts}
            <select
              class="input-field py-1! px-2.5! w-auto! text-[13px]!"
              bind:value={policyEnvId}
              onchange={() => {
                policyNotice = "";
                void loadSecurityFor(policyEnvId);
              }}
            >
              {#each appStore.environments as env (env.id)}
                <option value={env.id}>{appStore.envDisplayName(env.id)}</option>
              {/each}
            </select>
          {/if}
          {#if scannerStatus}
            <span
              class="rounded-full border px-2.5 py-0.5 text-[12.5px] font-medium {scannerStatus.ready
                ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                : 'border-amber-500/35 bg-amber-500/10 text-amber-400'}"
            >
              {scannerStatus.ready
                ? `Ready (${scannerStatus.via})`
                : `Not pulled yet (~${scannerStatus.approxMb} MB)`}
            </span>
          {/if}
          <button
            type="button"
            class="btn btn-normal btn-sm"
            onclick={handlePullScanner}
          >
            <Download class="h-3.5 w-3.5" />
            Pull / Update Scanner
          </button>
        </div>
      </div>

      {#if scannerPullOp}
        <div transition:slide={{ duration: 220 }}>
          <OperationTerminal
            operationId={scannerPullOp.id}
            envId={scannerPullOp.envId}
            label={scannerPullOp.label}
            inline
            onclose={() => (scannerPullOp = null)}
            ondone={() => void loadSecurityFor(policyEnvId)}
          />
        </div>
      {/if}

      <form class="grid grid-cols-1 gap-4 md:grid-cols-12 items-end" onsubmit={handleSavePolicy}>
        <div class="md:col-span-4">
          <label class="block text-[13.5px] font-medium mb-1" for="scanner-eng">
            Scanner Engine
          </label>
          <select id="scanner-eng" class="input-field" bind:value={scannerEngine}>
            <option value="grype">Grype — anchore/grype (~31 MB, fastest)</option>
            <option value="trivy">Trivy — aquasec/trivy (~64 MB)</option>
          </select>
        </div>

        <div class="md:col-span-2">
          <label class="block text-[13.5px] font-medium mb-1" for="max-crit">
            Max Critical
          </label>
          <input
            id="max-crit"
            type="number"
            min="0"
            placeholder="Unlimited"
            class="input-field font-mono"
            bind:value={maxCritical}
          />
        </div>

        <div class="md:col-span-2">
          <label class="block text-[13.5px] font-medium mb-1" for="max-high">
            Max High
          </label>
          <input
            id="max-high"
            type="number"
            min="0"
            placeholder="Unlimited"
            class="input-field font-mono"
            bind:value={maxHigh}
          />
        </div>

        <div class="md:col-span-4 flex flex-col gap-2">
          <label class="flex items-center gap-2 text-[13.5px] cursor-pointer">
            <input type="checkbox" bind:checked={safePullEnabled} class="h-4 w-4" />
            <span class="font-medium text-slate-900 dark:text-[#f0f6fc]">Use "Safe-Pull" for updates</span>
          </label>
          <label class="flex items-center gap-2 text-[13px] text-slate-600 dark:text-[#b1b8c0] cursor-pointer">
            <input type="checkbox" bind:checked={blockRegressionsOnly} class="h-4 w-4" />
            <span>Only allow updates that reduce or maintain CVEs vs running image</span>
          </label>
        </div>

        <div class="md:col-span-12 flex items-center justify-between gap-3 pt-1">
          <div class="text-[13.5px]">
            {#if policyNotice}
              <span class="text-emerald-400">{policyNotice}</span>
            {:else if policyError}
              <span class="text-rose-400">{policyError}</span>
            {/if}
          </div>
          <button type="submit" class="btn btn-primary" disabled={savingPolicy}>
            {savingPolicy ? "Saving..." : "Save Security Policy"}
          </button>
        </div>
      </form>
    </div>

    <!-- About & Self-Update -->
    <div class="shadow-box big-padding flex flex-col gap-4 lg:col-span-2">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2.5">
          <Info class="h-5 w-5 text-[#74c2ff]" />
          <div>
            <h2>About &amp; Self-Update</h2>
            <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
              {#if localBuild?.version}
                Version <span class="font-mono text-slate-700 dark:text-[#d0d7de]">{localBuild.version}</span>{#if localBuild.buildTime} · Built <span class="font-mono">{localBuild.buildTime}</span>{/if}
              {:else}
                Docking self-hosted Docker &amp; Compose workbench.
              {/if}
            </p>
          </div>
        </div>

        {#if canSelfUpgrade && localSelfStack}
          <div class="flex flex-wrap items-center gap-2.5">
            {#if localSelfStack.updateAvailable}
              <span class="badge-update rounded-full px-2.5 py-0.5 text-[12.5px] font-medium">
                Update available
              </span>
            {/if}
            <button
              type="button"
              class="btn btn-sm {localSelfStack.updateAvailable
                ? 'border border-amber-500/45 bg-amber-500/15 text-amber-600 dark:text-amber-300 hover:bg-amber-500/25'
                : 'btn-normal'}"
              disabled={upgradingSelf || appStore.selfRestarting}
              onclick={handleUpgradeDocking}
            >
              <CloudDownload class="h-4 w-4" />
              {appStore.selfRestarting
                ? "Restarting…"
                : upgradingSelf
                  ? "Upgrading…"
                  : "Upgrade Docking"}
            </button>
          </div>
        {/if}
      </div>

      {#if !canSelfUpgrade}
        <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
          {#if !localBuild?.isContainer}
            Self-upgrade via the UI is available when Docking runs as a Docker container.
          {:else}
            Place Docking's <code class="font-mono">compose.yaml</code> inside
            <code class="font-mono">{stacksDir}/{localBuild?.selfStackName || "docking"}</code> to enable one-click self-upgrades from the UI.
          {/if}
        </p>
      {:else if localSelfStack}
        <p class="text-[13px] text-slate-500 dark:text-[#575c62]">
          Managed via stack <code class="font-mono">{localSelfStack.name}</code>. Upgrading pulls the latest image and spawns a short-lived sibling container to recreate Docking cleanly, then reloads this page once healthy.
        </p>
      {/if}

      {#if selfUpgradeError}
        <div class="text-[13.5px] text-rose-400">{selfUpgradeError}</div>
      {/if}

      {#if selfUpgradeOp}
        <div transition:slide={{ duration: 220 }}>
          <OperationTerminal
            operationId={selfUpgradeOp.id}
            envId="local"
            label={selfUpgradeOp.label}
            inline
            autoHideMs={0}
            onclose={() => {
              selfUpgradeOp = null;
              upgradingSelf = false;
            }}
            ondone={() => {
              if (!appStore.selfRestarting) {
                upgradingSelf = false;
              }
            }}
          />
        </div>
      {/if}
    </div>
  </div>
</div>
