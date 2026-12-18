<script lang="ts">
  import { X, Download, ExternalLink, Shield, Search } from "lucide-svelte";
  import { api, type ScanReport } from "../api/client";

  interface Props {
    report: ScanReport | null;
    envId?: string;
    onclose: () => void;
  }

  let { report, envId = "local", onclose }: Props = $props();

  let search = $state("");
  let sevFilter = $state<"ALL" | "CRITICAL" | "HIGH" | "MEDIUM" | "LOW">("ALL");

  const filtered = $derived.by(() => {
    if (!report) return [];
    const q = search.trim().toLowerCase();
    return (report.findings ?? []).filter((f) => {
      if (sevFilter !== "ALL" && f.severity !== sevFilter) return false;
      if (!q) return true;
      return (
        f.id.toLowerCase().includes(q) ||
        f.packageName.toLowerCase().includes(q) ||
        (f.title ?? "").toLowerCase().includes(q)
      );
    });
  });

  function sevStyle(sev: string): string {
    switch (sev) {
      case "CRITICAL":
        return "bg-rose-500/20 text-rose-400 border-rose-500/40";
      case "HIGH":
        return "bg-amber-500/20 text-amber-400 border-amber-500/40";
      case "MEDIUM":
        return "bg-sky-500/15 text-sky-400 border-sky-500/35";
      default:
        return "bg-slate-500/15 text-slate-400 border-slate-500/30";
    }
  }
</script>

{#if report}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={onclose}
  >
    <div
      class="shadow-box big-padding w-full max-w-5xl max-h-[88vh] flex flex-col gap-4"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <Shield class="h-5 w-5 text-[#74c2ff]" />
            <h2 class="truncate font-mono text-[18px]!">{report.imageRef}</h2>
          </div>
          <div class="mt-0.5 font-mono text-[12.5px] text-slate-500 dark:text-[#575c62]">
            {report.imageDigest.slice(0, 24)} · scanned via {report.scanner} · {new Date(report.scannedAt).toLocaleString()}
          </div>
        </div>

        <div class="flex items-center gap-2">
          <a href={api.cveExportUrl(report.imageDigest, "json", envId)} class="btn btn-normal btn-sm">
            <Download class="h-3.5 w-3.5" />
            JSON
          </a>
          <a href={api.cveExportUrl(report.imageDigest, "csv", envId)} class="btn btn-normal btn-sm">
            CSV
          </a>
          <a href={api.cveExportUrl(report.imageDigest, "sarif", envId)} class="btn btn-normal btn-sm">
            SARIF
          </a>
          <button class="btn btn-normal btn-sm px-2!" onclick={onclose}>
            <X class="h-4 w-4" />
          </button>
        </div>
      </div>

      <!-- Severity Summary + Filter Controls -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-1.5">
          <button class="pill-tab text-[13px]! py-1! px-3! {sevFilter === 'ALL' ? 'active' : ''}" onclick={() => (sevFilter = "ALL")}>
            All ({report.findings.length})
          </button>
          <button class="pill-tab text-[13px]! py-1! px-3! {sevFilter === 'CRITICAL' ? 'active' : ''}" onclick={() => (sevFilter = "CRITICAL")}>
            Critical ({report.criticalCount})
          </button>
          <button class="pill-tab text-[13px]! py-1! px-3! {sevFilter === 'HIGH' ? 'active' : ''}" onclick={() => (sevFilter = "HIGH")}>
            High ({report.highCount})
          </button>
          <button class="pill-tab text-[13px]! py-1! px-3! {sevFilter === 'MEDIUM' ? 'active' : ''}" onclick={() => (sevFilter = "MEDIUM")}>
            Medium ({report.mediumCount})
          </button>
          <button class="pill-tab text-[13px]! py-1! px-3! {sevFilter === 'LOW' ? 'active' : ''}" onclick={() => (sevFilter = "LOW")}>
            Low ({report.lowCount})
          </button>
        </div>

        <div class="relative w-56">
          <Search class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
          <input bind:value={search} placeholder="Filter CVE or package..." class="input-field py-1! pl-8! text-[13px]!" />
        </div>
      </div>

      <!-- Findings List -->
      <div class="flex-1 overflow-y-auto inset-surface p-2">
        {#if filtered.length === 0}
          <div class="py-12 text-center text-[14.5px] text-slate-500 dark:text-[#575c62]">
            {report.findings.length === 0
              ? "No vulnerabilities reported for this image."
              : "No findings match this filter."}
          </div>
        {:else}
          <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/60">
            {#each filtered as f, idx (idx)}
              <div class="flex flex-wrap items-center justify-between gap-3 px-3 py-2.5 text-[13.5px]">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="rounded-full border px-2 py-0.5 text-[11.5px] font-semibold {sevStyle(f.severity)}">
                      {f.severity}
                    </span>
                    {#if f.url}
                      <a
                        href={f.url}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="inline-flex items-center gap-1 font-mono font-semibold text-[#74c2ff] hover:underline"
                      >
                        {f.id}
                        <ExternalLink class="h-3 w-3" />
                      </a>
                    {:else}
                      <span class="font-mono font-semibold text-slate-900 dark:text-[#f0f6fc]">{f.id}</span>
                    {/if}
                    <span class="font-mono text-slate-700 dark:text-[#b1b8c0]">
                      {f.packageName}@{f.installedVersion}
                    </span>
                    {#if f.fixedVersion}
                      <span class="rounded bg-emerald-500/15 px-1.5 py-0.5 font-mono text-[12px] text-emerald-400">
                        fix → {f.fixedVersion}
                      </span>
                    {:else}
                      <span class="text-[12px] text-slate-500 dark:text-[#575c62]">unfixed</span>
                    {/if}
                  </div>
                  {#if f.title}
                    <div class="mt-0.5 text-[12.5px] text-slate-500 dark:text-[#575c62] line-clamp-1">
                      {f.title}
                    </div>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
