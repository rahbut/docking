<script lang="ts">
  interface Props {
    status: string;
    health?: string;
  }
  let { status, health = "" }: Props = $props();

  const effective = $derived(health ? health.toLowerCase() : status.toLowerCase());

  const style = $derived.by(() => {
    switch (effective) {
      case "running":
      case "healthy":
        return "bg-emerald-500/15 text-emerald-400 border-emerald-500/30 dark:text-emerald-300";
      case "starting":
      case "partial":
      case "restarting":
      case "paused":
        return "bg-amber-500/15 text-amber-600 border-amber-500/30 dark:text-amber-300";
      case "unhealthy":
      case "dead":
      case "failed":
        return "bg-rose-500/15 text-rose-500 border-rose-500/30 dark:text-rose-300";
      case "created":
        return "bg-sky-500/15 text-sky-500 border-sky-500/30 dark:text-sky-300";
      default:
        return "bg-slate-500/15 text-slate-500 border-slate-500/30 dark:text-slate-400";
    }
  });

  const dotColor = $derived.by(() => {
    switch (effective) {
      case "running":
      case "healthy":
        return "bg-emerald-400";
      case "starting":
      case "partial":
      case "restarting":
      case "paused":
        return "bg-amber-400";
      case "unhealthy":
      case "dead":
      case "failed":
        return "bg-rose-400";
      case "created":
        return "bg-sky-400";
      default:
        return "bg-slate-400";
    }
  });

  const label = $derived(health ? `${status} · ${health}` : status);
</script>

<span
  class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[13px] font-medium capitalize {style}"
>
  <span class="h-1.5 w-1.5 rounded-full {dotColor}"></span>
  {label}
</span>
