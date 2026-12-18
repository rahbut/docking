<script lang="ts">
  import { onDestroy } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import "@xterm/xterm/css/xterm.css";
  import { X, CheckCircle2, AlertCircle, ShieldAlert, Loader2, Terminal as TerminalIcon } from "lucide-svelte";
  import { appStore } from "../stores/app.svelte";
  import type { OperationSnapshot } from "../api/client";

  interface Props {
    operationId: string;
    envId?: string;
    label: string;
    inline?: boolean;
    isSelfStack?: boolean;
    autoHideMs?: number;
    onclose?: () => void;
    ondone?: (snapshot?: OperationSnapshot) => void;
  }

  let {
    operationId,
    envId = appStore.envId,
    label,
    inline = false,
    isSelfStack = false,
    autoHideMs = 2500,
    onclose,
    ondone,
  }: Props = $props();

  let status = $state<"running" | "succeeded" | "failed" | "blocked">("running");
  let errorMsg = $state("");
  let selfRestarting = $state(false);
  let remoteRestartTarget = $state<string | null>(null);
  let termHost: HTMLDivElement | null = $state(null);

  let term: Terminal | null = null;
  let es: EventSource | null = null;
  let autoHideTimer: ReturnType<typeof setTimeout> | null = null;

  function teardown() {
    if (autoHideTimer) {
      clearTimeout(autoHideTimer);
      autoHideTimer = null;
    }
    es?.close();
    es = null;
    term?.dispose();
    term = null;
  }

  function attach(opId: string) {
    teardown();
    if (!termHost || !opId) return;

    status = "running";
    errorMsg = "";
    selfRestarting = false;
    remoteRestartTarget = null;

    // Match backend ComposePTYCols (105) x ComposePTYRows (12) so Docker Compose
    // TUI progress bars and ESC[nA cursor-up redraws land on the exact lines.
    term = new Terminal({
      cols: 105,
      rows: 12,
      disableStdin: true,
      cursorBlink: false,
      cursorStyle: "underline",
      cursorInactiveStyle: "none",
      convertEol: false,
      scrollback: 2000,
      fontFamily:
        '"JetBrains Mono", SFMono-Regular, Menlo, Monaco, Consolas, monospace',
      fontSize: 13,
      lineHeight: 1.35,
      theme: {
        background: "#070a10",
        foreground: "#d0d7de",
        cursor: "#070a10",
        selectionBackground: "rgba(116, 194, 255, 0.25)",
        black: "#161b22",
        red: "#ff7b72",
        green: "#86e6a9",
        yellow: "#f8a306",
        blue: "#74c2ff",
        magenta: "#d2a8ff",
        cyan: "#79c0ff",
        white: "#b1b8c0",
        brightBlack: "#6e7681",
        brightGreen: "#86e6a9",
        brightBlue: "#74c2ff",
        brightWhite: "#f0f6fc",
      },
    });
    term.open(termHost);

    const targetEnv = envId || appStore.envId || "local";
    const stream = new EventSource(
      `/api/v1/environments/${encodeURIComponent(targetEnv)}/operations/${encodeURIComponent(opId)}/stream`,
    );
    es = stream;

    stream.addEventListener("output", (e: MessageEvent) => {
      try {
        const parsed = JSON.parse(e.data) as { chunk: string };
        term?.write(parsed.chunk);
      } catch {
        // ignore
      }
    });

    stream.addEventListener("done", (e: MessageEvent) => {
      let snap: OperationSnapshot | undefined;
      try {
        snap = JSON.parse(e.data) as OperationSnapshot;
        status = snap.status;
        errorMsg = snap.error ?? "";
        const selfMeta = snap.metadata as { selfUpdate?: boolean; bootId?: string } | undefined;
        if (selfMeta?.selfUpdate) {
          selfRestarting = true;
          if (targetEnv === "local") {
            term?.write(
              "\r\n\x1b[36m↻ Restarting Docking — waiting for the new container to become healthy…\x1b[0m\r\n",
            );
            appStore.beginSelfReload(selfMeta.bootId, true);
          } else {
            const hostName = appStore.envDisplayName(targetEnv);
            remoteRestartTarget = targetEnv;
            term?.write(
              `\r\n\x1b[36m↻ Restarting Docking agent on ${hostName} — waiting for it to come back online…\x1b[0m\r\n`,
            );
            appStore.beginRemoteReload(targetEnv, selfMeta.bootId, true);
          }
        } else if (snap.status === "succeeded") {
          term?.write("\r\n\x1b[32m✓ Done\x1b[0m\r\n");
        }
      } catch {
        status = "succeeded";
      }
      es?.close();
      es = null;
      if (!selfRestarting) {
        void appStore.refreshAll();
        ondone?.(snap);
      }

      if (status === "succeeded" && !selfRestarting && autoHideMs > 0 && onclose) {
        autoHideTimer = setTimeout(() => {
          onclose();
        }, autoHideMs);
      }
    });

    stream.onerror = () => {
      if (status === "running") {
        if (targetEnv === "local" && (appStore.selfRestarting || isSelfStack)) {
          selfRestarting = true;
          status = "succeeded";
          term?.write(
            "\r\n\x1b[36m↻ Docking is restarting — waiting for the new container to become healthy…\x1b[0m\r\n",
          );
          appStore.beginSelfReload(undefined, true);
        } else if (targetEnv !== "local" && (appStore.isEnvRestarting(targetEnv) || isSelfStack)) {
          const hostName = appStore.envDisplayName(targetEnv);
          selfRestarting = true;
          remoteRestartTarget = targetEnv;
          status = "succeeded";
          errorMsg = "";
          term?.write(
            `\r\n\x1b[36m↻ Docking agent on ${hostName} is restarting — waiting for it to come back online…\x1b[0m\r\n`,
          );
          appStore.beginRemoteReload(targetEnv, undefined, true);
        } else {
          status = "failed";
          errorMsg = "Lost connection to operation stream";
          ondone?.();
        }
      }
      es?.close();
      es = null;
    };
  }

  $effect(() => {
    const id = operationId;
    const _targetEnv = envId;
    void _targetEnv;
    if (termHost && id) {
      attach(id);
    }
  });

  // Watch remote agent restart recovery and finish calmly
  $effect(() => {
    const target = remoteRestartTarget;
    if (!selfRestarting || !target) return;
    const restart = appStore.getEnvRestart(target);
    if (restart?.phase === "recovered") {
      selfRestarting = false;
      remoteRestartTarget = null;
      status = "succeeded";
      errorMsg = "";
      term?.write(
        `\r\n\x1b[32m✓ ${restart.hostName} is back online${restart.newVersion ? ` (${restart.newVersion})` : ""}\x1b[0m\r\n`,
      );
      ondone?.();
      if (autoHideMs > 0 && onclose) {
        autoHideTimer = setTimeout(() => {
          onclose();
        }, Math.max(autoHideMs, 3000));
      }
    }
  });

  onDestroy(teardown);
</script>

<div
  class="shadow-box big-padding border border-slate-200 dark:border-[#1d2634] {inline
    ? ''
    : 'w-[min(860px,calc(100vw-2rem))]'}"
>
  <div class="flex items-center justify-between gap-3 mb-3">
    <div class="flex items-center gap-2.5 min-w-0">
      {#if status === "running" || selfRestarting}
        <Loader2 class="h-4 w-4 animate-spin text-[#74c2ff] shrink-0" />
      {:else if status === "succeeded"}
        <CheckCircle2 class="h-4 w-4 text-[#86e6a9] shrink-0" />
      {:else if status === "blocked"}
        <ShieldAlert class="h-4 w-4 text-[#f8a306] shrink-0" />
      {:else}
        <AlertCircle class="h-4 w-4 text-rose-400 shrink-0" />
      {/if}
      <TerminalIcon class="h-4 w-4 text-slate-400 shrink-0" />
      <span class="font-medium text-[15px] text-slate-900 dark:text-[#f0f6fc] truncate">
        {label || "Compose Operation"}
      </span>
      <span
        class="rounded-full px-2 py-0.5 text-[12px] font-medium capitalize {selfRestarting || status === 'running'
          ? 'bg-[#74c2ff]/15 text-[#74c2ff]'
          : status === 'succeeded'
            ? 'bg-emerald-500/15 text-emerald-400'
            : status === 'blocked'
              ? 'bg-amber-500/15 text-amber-400'
              : 'bg-rose-500/15 text-rose-400'}"
      >
        {selfRestarting ? "restarting" : status}
      </span>
    </div>

    {#if selfRestarting}
      <span class="text-[12px] text-[#74c2ff] shrink-0">
        {remoteRestartTarget ? "Waiting for agent…" : "Waiting for restart…"}
      </span>
    {:else if status === "running"}
      <span class="text-[12px] text-slate-500 dark:text-[#575c62] shrink-0">
        Runs in background
      </span>
    {:else if onclose}
      <button
        class="btn btn-normal btn-sm shrink-0"
        aria-label="Dismiss output"
        onclick={onclose}
      >
        <X class="h-3.5 w-3.5" />
        Dismiss
      </button>
    {/if}
  </div>

  <div
    class="inset-surface overflow-x-auto p-3"
    style="background: #070a10;"
  >
    <div bind:this={termHost} class="min-w-fit"></div>
  </div>

  {#if errorMsg}
    <p class="mt-2.5 text-[13.5px] text-rose-400">{errorMsg}</p>
  {/if}
</div>
