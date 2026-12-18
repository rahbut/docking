<script lang="ts">
  import { onDestroy } from "svelte";
  import { Search, Download, RefreshCw, WrapText, ArrowDownToLine } from "lucide-svelte";

  interface Props {
    containerId: string;
    containerName?: string;
    envId?: string;
    height?: string;
  }

  let {
    containerId,
    containerName = "container",
    envId = "local",
    height = "500px",
  }: Props = $props();

  let rawLines = $state<string[]>([]);
  let search = $state("");
  let tail = $state("300");
  let autoScroll = $state(true);
  let wrapLines = $state(true);
  let streaming = $state(false);

  let logEl: HTMLDivElement | null = $state(null);
  let es: EventSource | null = null;
  let pendingPartial = "";

  const ANSI_FG: Record<number, string> = {
    30: "#6e7681",
    31: "#ff7b72",
    32: "#86e6a9",
    33: "#f8a306",
    34: "#74c2ff",
    35: "#d2a8ff",
    36: "#79c0ff",
    37: "#d0d7de",
    90: "#6e7681",
    91: "#ffa198",
    92: "#a5f3c0",
    93: "#ffd166",
    94: "#9dd1ff",
    95: "#e2c5ff",
    96: "#a5d6ff",
    97: "#f0f6fc",
  };

  function escapeHtml(s: string): string {
    return s
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  // Lightweight safe ANSI SGR -> HTML spans renderer
  function ansiToHtml(line: string): string {
    const escaped = escapeHtml(line);
    // Strip non-SGR escape sequences safely
    const parts = escaped.split(/\x1b\[([0-9;]*)m/);
    if (parts.length === 1) return escaped;

    let html = "";
    let color = "";
    let bold = false;
    let dim = false;

    for (let i = 0; i < parts.length; i++) {
      if (i % 2 === 0) {
        const text = parts[i];
        if (!text) continue;
        if (!color && !bold && !dim) {
          html += text;
        } else {
          const styles: string[] = [];
          if (color) styles.push(`color:${color}`);
          if (bold) styles.push("font-weight:600");
          if (dim) styles.push("opacity:0.65");
          html += `<span style="${styles.join(";")}">${text}</span>`;
        }
      } else {
        const codes = parts[i] === "" ? [0] : parts[i].split(";").map((n) => parseInt(n, 10));
        for (const c of codes) {
          if (c === 0) {
            color = "";
            bold = false;
            dim = false;
          } else if (c === 1) {
            bold = true;
          } else if (c === 2) {
            dim = true;
          } else if (c === 22) {
            bold = false;
            dim = false;
          } else if (c === 39) {
            color = "";
          } else if (ANSI_FG[c]) {
            color = ANSI_FG[c];
          }
        }
      }
    }
    return html;
  }

  function stripAnsi(s: string): string {
    return s.replace(/\x1b\[[0-9;]*[a-zA-Z]/g, "");
  }

  const visibleLines = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return rawLines;
    return rawLines.filter((l) => stripAnsi(l).toLowerCase().includes(q));
  });

  function stopStream() {
    es?.close();
    es = null;
    streaming = false;
  }

  function startStream() {
    stopStream();
    rawLines = [];
    pendingPartial = "";
    if (!containerId) return;

    streaming = true;
    const url = `/api/v1/environments/${envId}/containers/${encodeURIComponent(containerId)}/logs?tail=${encodeURIComponent(tail)}&follow=true`;
    const stream = new EventSource(url);
    es = stream;

    stream.addEventListener("log", (e: MessageEvent) => {
      try {
        const parsed = JSON.parse(e.data) as { chunk: string };
        const combined = pendingPartial + parsed.chunk;
        const split = combined.split("\n");
        pendingPartial = split.pop() ?? "";
        if (split.length > 0) {
          const next = [...rawLines, ...split];
          rawLines = next.length > 5000 ? next.slice(next.length - 5000) : next;
        }
        if (autoScroll) {
          queueMicrotask(() => {
            if (logEl) logEl.scrollTop = logEl.scrollHeight;
          });
        }
      } catch {
        // ignore
      }
    });

    stream.addEventListener("end", () => {
      if (pendingPartial) {
        rawLines = [...rawLines, pendingPartial];
        pendingPartial = "";
      }
      stream.close();
      if (es === stream) es = null;
      streaming = false;
    });

    stream.onerror = () => {
      streaming = false;
    };
  }

  $effect(() => {
    void containerId;
    void tail;
    startStream();
  });

  onDestroy(stopStream);

  function downloadLogs() {
    const plain = [...rawLines, ...(pendingPartial ? [pendingPartial] : [])]
      .map(stripAnsi)
      .join("\n");
    const blob = new Blob([plain], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    const stamp = new Date().toISOString().replace(/[:.]/g, "-");
    a.download = `${containerName || containerId.slice(0, 12)}-${stamp}.log`;
    a.click();
    URL.revokeObjectURL(url);
  }
</script>

<div class="flex flex-col gap-3">
  <!-- Toolbar -->
  <div class="flex flex-wrap items-center justify-between gap-2.5">
    <div class="relative flex-1 min-w-[200px] max-w-md">
      <Search class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
      <input
        bind:value={search}
        placeholder="Filter log lines..."
        class="input-field py-1.5! pl-9! text-[13.5px]!"
      />
    </div>

    <div class="flex flex-wrap items-center gap-2 text-[13px]">
      <span class="font-mono text-slate-500 dark:text-[#575c62]">
        {visibleLines.length} lines{streaming ? " · live" : ""}
      </span>

      <select
        class="input-field py-1! px-2.5! w-auto! text-[13px]!"
        bind:value={tail}
        title="Tail lines"
      >
        <option value="100">Tail 100</option>
        <option value="300">Tail 300</option>
        <option value="1000">Tail 1000</option>
        <option value="5000">Tail 5000</option>
      </select>

      <button
        class="btn btn-sm {autoScroll ? 'btn-primary' : 'btn-normal'}"
        title="Auto-scroll to bottom"
        onclick={() => {
          autoScroll = !autoScroll;
          if (autoScroll && logEl) logEl.scrollTop = logEl.scrollHeight;
        }}
      >
        <ArrowDownToLine class="h-3.5 w-3.5" />
        Follow
      </button>

      <button
        class="btn btn-sm {wrapLines ? 'btn-primary' : 'btn-normal'}"
        title="Wrap long lines"
        onclick={() => (wrapLines = !wrapLines)}
      >
        <WrapText class="h-3.5 w-3.5" />
      </button>

      <button class="btn btn-normal btn-sm" title="Download logs" onclick={downloadLogs}>
        <Download class="h-3.5 w-3.5" />
      </button>

      <button class="btn btn-normal btn-sm" title="Reload logs" onclick={startStream}>
        <RefreshCw class="h-3.5 w-3.5" />
      </button>
    </div>
  </div>

  <!-- ANSI Log Canvas -->
  <div
    bind:this={logEl}
    class="inset-surface font-mono text-[13px] leading-relaxed p-4 overflow-auto text-[#d0d7de]"
    style="height: {height}; background: #070a10;"
  >
    {#if visibleLines.length === 0}
      <div class="text-[#575c62]">
        {search ? "No log lines match your filter." : "Waiting for log output..."}
      </div>
    {:else}
      {#each visibleLines as line, idx (idx)}
        <div class="{wrapLines ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'} hover:bg-white/[0.03] px-1 rounded-xs">
          {@html ansiToHtml(line)}
        </div>
      {/each}
    {/if}
  </div>
</div>
