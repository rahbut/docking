<script lang="ts">
  interface Props {
    label: string;
    percent: number;
    valueText: string;
  }
  let { label, percent, valueText }: Props = $props();

  const clamped = $derived(Math.max(0, Math.min(100, Number.isFinite(percent) ? percent : 0)));
  const barColor = $derived(
    clamped > 85
      ? "bg-rose-500"
      : clamped > 60
        ? "bg-amber-400"
        : "bg-gradient-to-r from-[#74c2ff] to-[#86e6a9]",
  );
</script>

<div class="flex flex-col gap-1 min-w-[110px]">
  <div class="flex items-center justify-between text-[13px] leading-none">
    <span class="text-slate-500 dark:text-[#575c62]">{label}</span>
    <span class="font-mono tabular-nums text-slate-700 dark:text-[#b1b8c0]">{valueText}</span>
  </div>
  <div class="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-[#161b22]">
    <div
      class="h-full rounded-full transition-all duration-300 {barColor}"
      style="width: {clamped}%"
    ></div>
  </div>
</div>
