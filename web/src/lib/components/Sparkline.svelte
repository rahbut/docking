<script lang="ts">
  interface Props {
    label: string;
    valueText: string;
    points: number[];
    max?: number;
    autoScale?: boolean;
    minCeiling?: number;
    accent?: "sky" | "mint" | "teal" | "amber" | "auto";
    compact?: boolean;
    sampleIntervalSec?: number;
    formatPoint?: (value: number) => string;
  }

  let {
    label,
    valueText,
    points,
    max = 100,
    autoScale = true,
    minCeiling = 5,
    accent = "auto",
    compact = false,
    sampleIntervalSec = 3,
    formatPoint,
  }: Props = $props();

  const uid = `spark-${Math.random().toString(36).slice(2, 9)}`;
  const width = 96;
  const height = $derived(compact ? 22 : 28);

  let hoverIdx = $state<number | null>(null);

  const src = $derived(points.length >= 2 ? points : [points[0] ?? 0, points[0] ?? 0]);

  const normalized = $derived.by(() => {
    const peak = Math.max(...src, 0);
    const ceiling = autoScale
      ? Math.max(peak * 1.25, minCeiling, 0.001)
      : Math.max(max, peak, 1);
    return src.map((v, idx) => {
      const x = (idx / Math.max(src.length - 1, 1)) * width;
      const clamped = Math.max(0, Math.min(ceiling, v));
      const y = height - 2 - (clamped / ceiling) * (height - 4);
      return { x, y, value: v };
    });
  });

  const linePath = $derived(
    normalized.map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(" "),
  );

  const areaPath = $derived(
    normalized.length > 0
      ? `${linePath} L${width},${height} L0,${height} Z`
      : "",
  );

  const latest = $derived(points.length > 0 ? points[points.length - 1] : 0);

  const strokeColor = $derived.by(() => {
    if (accent === "sky") return "#74c2ff";
    if (accent === "mint") return "#86e6a9";
    if (accent === "teal") return "#2dd4bf";
    if (accent === "amber") return "#f59e0b";
    if (latest > 85) return "#f43f5e";
    if (latest > 65) return "#f8a306";
    return "#74c2ff";
  });

  function formatAgo(stepsBack: number): string {
    const sec = stepsBack * sampleIntervalSec;
    if (sec <= 0) return "now";
    if (sec < 60) return `-${sec}s`;
    const m = Math.floor(sec / 60);
    const s = sec % 60;
    return s > 0 ? `-${m}m${s}s` : `-${m}m`;
  }

  const hoveredPoint = $derived(
    hoverIdx !== null && normalized[hoverIdx] ? normalized[hoverIdx] : null,
  );

  const displayValue = $derived.by(() => {
    if (hoverIdx === null || !hoveredPoint) return valueText;
    const formatted = formatPoint ? formatPoint(hoveredPoint.value) : hoveredPoint.value.toFixed(1);
    const ago = formatAgo(normalized.length - 1 - hoverIdx);
    return `${formatted} · ${ago}`;
  });

  function handleMouseMove(e: MouseEvent) {
    const el = e.currentTarget as HTMLElement;
    const rect = el.getBoundingClientRect();
    if (rect.width <= 0 || normalized.length === 0) return;
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    hoverIdx = Math.round(ratio * (normalized.length - 1));
  }
</script>

<div class="flex flex-col gap-1 min-w-[96px]">
  <div class="flex items-center justify-between gap-2 text-[12.5px] leading-none">
    <span class="text-slate-500 dark:text-[#575c62]">{label}</span>
    <span class="font-mono tabular-nums text-slate-700 dark:text-[#b1b8c0] truncate">
      {displayValue}
    </span>
  </div>
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="relative w-full cursor-crosshair"
    style="height: {height}px"
    onmousemove={handleMouseMove}
    onmouseleave={() => (hoverIdx = null)}
  >
    <svg
      viewBox="0 0 {width} {height}"
      preserveAspectRatio="none"
      class="block h-full w-full overflow-visible"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={uid} x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stop-color={strokeColor} stop-opacity="0.32" />
          <stop offset="100%" stop-color={strokeColor} stop-opacity="0.02" />
        </linearGradient>
      </defs>
      {#if areaPath}
        <path d={areaPath} fill="url(#{uid})" />
        <path
          d={linePath}
          fill="none"
          stroke={strokeColor}
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
          vector-effect="non-scaling-stroke"
        />
      {/if}
      {#if hoveredPoint}
        <line
          x1={hoveredPoint.x}
          x2={hoveredPoint.x}
          y1="0"
          y2={height}
          stroke={strokeColor}
          stroke-opacity="0.4"
          stroke-width="1"
          stroke-dasharray="2,2"
          vector-effect="non-scaling-stroke"
        />
      {/if}
    </svg>
    {#if hoveredPoint}
      <span
        class="pointer-events-none absolute h-1.5 w-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full"
        style="left: {(hoveredPoint.x / width) * 100}%; top: {(hoveredPoint.y / height) * 100}%; background-color: {strokeColor};"
      ></span>
    {/if}
  </div>
</div>
