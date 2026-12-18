<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import { FitAddon } from "@xterm/addon-fit";
  import "@xterm/xterm/css/xterm.css";

  interface Props {
    containerId: string;
    envId?: string;
    shell?: string;
  }

  let { containerId, envId = "local", shell = "" }: Props = $props();

  let termEl: HTMLDivElement;
  let status = $state<"connecting" | "connected" | "closed">("connecting");

  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let ws: WebSocket | null = null;
  let resizeObs: ResizeObserver | null = null;

  function connect() {
    cleanup();
    status = "connecting";

    term = new Terminal({
      cursorBlink: true,
      fontFamily:
        '"JetBrains Mono", SFMono-Regular, Menlo, Monaco, Consolas, monospace',
      fontSize: 13.5,
      lineHeight: 1.3,
      theme: {
        background: "#070a10",
        foreground: "#d0d7de",
        cursor: "#74c2ff",
        selectionBackground: "rgba(116, 194, 255, 0.25)",
      },
    });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(termEl);
    fit.fit();

    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const qs = shell ? `?shell=${encodeURIComponent(shell)}` : "";
    const url = `${proto}//${window.location.host}/api/v1/environments/${envId}/containers/${encodeURIComponent(containerId)}/exec${qs}`;

    ws = new WebSocket(url);
    ws.binaryType = "arraybuffer";

    ws.onopen = () => {
      status = "connected";
      if (fit && term) {
        fit.fit();
        ws?.send(
          JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }),
        );
      }
      term?.focus();
    };

    ws.onmessage = (evt) => {
      if (evt.data instanceof ArrayBuffer) {
        term?.write(new Uint8Array(evt.data));
      } else if (typeof evt.data === "string") {
        term?.write(evt.data);
      }
    };

    ws.onclose = () => {
      status = "closed";
      term?.writeln("\r\n\x1b[90m[session closed]\x1b[0m");
    };

    term.onData((data) => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "input", data }));
      }
    });

    resizeObs = new ResizeObserver(() => {
      if (fit && term && ws && ws.readyState === WebSocket.OPEN) {
        fit.fit();
        ws.send(
          JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }),
        );
      }
    });
    resizeObs.observe(termEl);
  }

  function cleanup() {
    resizeObs?.disconnect();
    resizeObs = null;
    ws?.close();
    ws = null;
    term?.dispose();
    term = null;
    fit = null;
  }

  onMount(() => {
    connect();
  });

  onDestroy(() => {
    cleanup();
  });
</script>

<div class="flex flex-col gap-3">
  <div class="flex items-center justify-between text-[13px]">
    <div class="flex items-center gap-2">
      <span
        class="h-2 w-2 rounded-full {status === 'connected'
          ? 'bg-emerald-400'
          : status === 'connecting'
            ? 'bg-amber-400'
            : 'bg-slate-500'}"
      ></span>
      <span class="text-slate-500 dark:text-[#b1b8c0] capitalize">{status}</span>
    </div>
    <button class="btn btn-normal btn-sm" onclick={connect}>Reconnect</button>
  </div>
  <div
    bind:this={termEl}
    class="inset-surface w-full overflow-hidden p-2"
    style="height: 460px; background: #070a10;"
  ></div>
</div>
