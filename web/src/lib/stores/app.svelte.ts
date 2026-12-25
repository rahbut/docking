import {
  api,
  type BuildInfo,
  type ContainerStats,
  type ContainerSummary,
  type DockerEvent,
  type EnvironmentStatus,
  type FleetHostOverview,
  type FleetOverviewResponse,
  type FleetTotals,
  type OverviewData,
  type PortMapping,
  type Stack,
  type User,
} from "../api/client";

export type SystemTab = "containers" | "images" | "volumes" | "networks" | "security";

export type RouteView =
  | { page: "home" }
  | { page: "stack-detail"; name: string; envId?: string }
  | { page: "container-detail"; id: string; envId?: string }
  | { page: "system"; tab: SystemTab }
  | { page: "settings" };

export interface EndpointLink {
  label: string;
  url: string;
  kind: "proxy" | "port";
}

export interface StackMetrics {
  cpuPct: number;
  memUsage: number;
  memPct: number;
  cpuHistory: number[];
  memHistory: number[];
  memBytesHistory: number[];
  runningCount: number;
  totalCount: number;
  containers: ContainerSummary[];
  links: EndpointLink[];
}

export interface ConfirmOptions {
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: "danger" | "warning" | "primary";
}

export interface SecurityScanOp {
  id: string;
  envId: string;
  label: string;
  running: boolean;
  startedAt: number;
}

export interface RemoteRestartState {
  envId: string;
  hostName: string;
  phase: "updating" | "restarting" | "reconnecting" | "recovered";
  message: string;
  oldBootId: string;
  newVersion?: string;
  startedAt: number;
}

type SSEBroadcastMessage =
  | { type: "ping" }
  | { type: "status"; connected: boolean }
  | { type: "stats"; payload: Record<string, ContainerStats> }
  | { type: "stats.history"; payload: Record<string, ContainerStats>[] }
  | { type: "docker.event"; payload: DockerEvent }
  | { type: "self.reloading"; envId?: string; bootId?: string };

export const STATS_INTERVAL_SEC = 3;
const MAX_HISTORY = 40; // 40 x 3s = 2m window (matches backend EventHub ring buffer)
const FLEET_POLL_MS = 6000;
const SAVED_ENV_KEY = "docking_selected_env";

function pushHistory(prev: number[] | undefined, value: number): number[] {
  const arr = prev ? [...prev, value] : [value];
  return arr.length > MAX_HISTORY ? arr.slice(arr.length - MAX_HISTORY) : arr;
}

export function extractLinksFromContainer(
  c: ContainerSummary,
  targetHost: string,
): EndpointLink[] {
  const links: EndpointLink[] = [];
  const seen = new Set<string>();

  // 1. Check reverse-proxy / explicit URL labels (Dockpeek-style)
  const labels = c.labels ?? {};
  for (const [k, v] of Object.entries(labels)) {
    if ((k === "docking.url" || k === "homepage.href") && v) {
      if (!seen.has(v)) {
        seen.add(v);
        links.push({ label: v.replace(/^https?:\/\//, ""), url: v, kind: "proxy" });
      }
    }
    if (k.startsWith("traefik.http.routers.") && k.endsWith(".rule")) {
      const matches = v.matchAll(/Host\(`([^`]+)`\)/g);
      for (const m of matches) {
        const host = m[1];
        const url = `https://${host}`;
        if (!seen.has(url)) {
          seen.add(url);
          links.push({ label: host, url, kind: "proxy" });
        }
      }
    }
  }

  // 2. Published host ports
  const sortedPorts = [...(c.ports ?? [])].sort(
    (a: PortMapping, b: PortMapping) => (a.publicPort ?? 0) - (b.publicPort ?? 0),
  );
  for (const p of sortedPorts) {
    if (!p.publicPort) continue;
    const key = `port:${p.publicPort}`;
    if (seen.has(key)) continue;
    seen.add(key);
    const scheme = p.publicPort === 443 || p.publicPort === 8443 ? "https" : "http";
    links.push({
      label: `:${p.publicPort}`,
      url: `${scheme}://${targetHost}:${p.publicPort}`,
      kind: "port",
    });
  }

  return links;
}

class AppStore {
  // Theme (dark by default)
  theme = $state<"dark" | "light">("dark");

  // Auth
  authLoading = $state(true);
  agentMode = $state(false);
  needsSetup = $state(false);
  hasPasskeys = $state(false);
  user = $state<User | null>(null);

  // Navigation & Multi-Host State
  route = $state<RouteView>({ page: "home" });
  environments = $state<EnvironmentStatus[]>([]);
  selectedEnvId = $state<string>("local"); // "all" | "local" | remote id
  activeConcreteEnvId = $state<string>("local"); // always a concrete env id
  fleet = $state<FleetOverviewResponse | null>(null);
  fleetLoading = $state(false);
  envProbingById = $state<Record<string, boolean>>({});
  commandPaletteOpen = $state(false);
  createStackOpen = $state(false);
  stackViewMode = $state<"cards" | "list">("cards");

  // Live Docker state (for activeConcreteEnvId)
  overview = $state<OverviewData | null>(null);
  localBuild = $state<BuildInfo | null>(null);
  selfRestarting = $state(false);
  selfRestartMessage = $state("");
  restartingEnvs = $state<Record<string, RemoteRestartState>>({});
  stacks = $state<Stack[]>([]);
  containers = $state<ContainerSummary[]>([]);
  statsByContainer = $state<Record<string, ContainerStats>>({});
  cpuHistoryByContainer = $state<Record<string, number[]>>({});
  memHistoryByContainer = $state<Record<string, number[]>>({});
  memBytesHistoryByContainer = $state<Record<string, number[]>>({});
  netHistoryByContainer = $state<Record<string, number[]>>({});
  diskHistoryByContainer = $state<Record<string, number[]>>({});
  hostCpuHistory = $state<number[]>([]);
  hostMemHistory = $state<number[]>([]);
  stackCpuHistory = $state<Record<string, number[]>>({});
  stackMemHistory = $state<Record<string, number[]>>({});
  stackMemBytesHistory = $state<Record<string, number[]>>({});
  recentEvents = $state<DockerEvent[]>([]);
  sseConnected = $state(false);

  // Security policy summary (drives Smart Update button for activeConcreteEnvId)
  safePullEnabled = $state(false);
  scannerEngine = $state<"grype" | "trivy">("grype");

  // Per-stack active async operations keyed by `${envId}:${stackName}`
  operationsByStack = $state<
    Record<string, { id: string; envId: string; label: string; startedAt: number }>
  >({});

  // Per-host background security scans & image operations (persist across host switching & navigation)
  securityScanOpsByEnv = $state<Record<string, SecurityScanOp>>({});
  imageOpsByEnv = $state<Record<string, SecurityScanOp>>({});

  // In-app confirmation modal state
  confirmDialog = $state<ConfirmOptions | null>(null);
  private confirmResolver: ((ok: boolean) => void) | null = null;

  private eventSource: EventSource | null = null;
  private sseChannel: BroadcastChannel | null = null;
  private sseLockRelease: (() => void) | null = null;
  private sseGeneration = 0;
  private sseEnvId = "";
  private visibilityHandler: (() => void) | null = null;
  private refreshTimer: ReturnType<typeof setTimeout> | null = null;
  private fleetTimer: ReturnType<typeof setInterval> | null = null;
  private fleetVisHandler: (() => void) | null = null;
  private rawStatsHistory: Record<string, ContainerStats>[] = [];
  private refreshSeq = 0;
  private selfReloadPolling = false;
  private selfReloadTimer: ReturnType<typeof setTimeout> | null = null;
  private remoteReloadPolling = new Set<string>();
  private remoteReloadTimers: Record<string, ReturnType<typeof setTimeout>> = {};
  private fleetMissCounts: Record<string, number> = {};
  private fleetEpoch = 0;
  private scanWatchTimer: ReturnType<typeof setInterval> | null = null;

  constructor() {
    if (typeof window !== "undefined") {
      const savedTheme = window.localStorage.getItem("docking_theme");
      this.setTheme(savedTheme === "light" ? "light" : "dark");
      const savedMode = window.localStorage.getItem("docking_stack_view");
      if (savedMode === "list" || savedMode === "cards") {
        this.stackViewMode = savedMode;
      }
      window.addEventListener("pagehide", () => {
        this.disconnectSSE();
        this.stopFleetPolling();
      });
    }
  }

  get hasMultipleHosts(): boolean {
    return this.environments.length > 1;
  }

  get isAllHosts(): boolean {
    return this.hasMultipleHosts && this.selectedEnvId === "all";
  }

  /** Concrete active environment ID (never "all"). */
  get envId(): string {
    return this.activeConcreteEnvId || "local";
  }

  get activeEnv(): EnvironmentStatus | null {
    return this.environments.find((e) => e.id === this.envId) ?? null;
  }

  get anyEnvProbing(): boolean {
    return Object.values(this.envProbingById).some(Boolean);
  }

  isEnvProbing(envId: string): boolean {
    return Boolean(this.envProbingById[envId]);
  }

  private setEnvProbing(envId: string, probing: boolean) {
    if (probing) {
      if (this.envProbingById[envId]) return;
      this.envProbingById = { ...this.envProbingById, [envId]: true };
      return;
    }
    if (!this.envProbingById[envId]) return;
    const next = { ...this.envProbingById };
    delete next[envId];
    this.envProbingById = next;
  }

  private clearProbingFor(ids: string[]) {
    let next: Record<string, boolean> | null = null;
    for (const id of ids) {
      if (!this.envProbingById[id]) continue;
      if (!next) next = { ...this.envProbingById };
      delete next[id];
    }
    if (next) this.envProbingById = next;
  }

  private computeFleetTotals(hosts: FleetHostOverview[]): FleetTotals {
    const totals: FleetTotals = {
      hostsTotal: hosts.length,
      hostsOnline: 0,
      stacksTotal: 0,
      stacksRunning: 0,
      stacksExited: 0,
      containersTotal: 0,
      containersRunning: 0,
      containersStopped: 0,
      containersUnhealthy: 0,
      updatesAvailable: 0,
      staleStacks: 0,
    };
    for (const h of hosts) {
      if (h.environment.connected) {
        totals.hostsOnline++;
      }
      if (h.overview) {
        totals.stacksTotal += h.overview.counts.stacksTotal;
        totals.stacksRunning += h.overview.counts.stacksRunning;
        totals.stacksExited += h.overview.counts.stacksExited;
        totals.containersTotal += h.overview.counts.containersTotal;
        totals.containersRunning += h.overview.counts.containersRunning;
        totals.containersStopped += h.overview.counts.containersStopped;
        totals.containersUnhealthy += h.overview.counts.containersUnhealthy;
        totals.updatesAvailable += h.overview.counts.updatesAvailable;
      }
      const staleSet = new Set<string>();
      for (const c of h.containers ?? []) {
        if (c.stack && c.state === "running" && c.image.startsWith("sha256:")) {
          staleSet.add(c.stack);
        }
      }
      totals.staleStacks += staleSet.size;
    }
    return totals;
  }

  get browserHost(): string {
    if (typeof window !== "undefined" && window.location.hostname) {
      return window.location.hostname;
    }
    return "localhost";
  }

  get activePublicHost(): string {
    return this.publicHostFor(this.envId);
  }

  publicHostFor(envId: string): string {
    const env =
      this.environments.find((e) => e.id === envId) ??
      this.fleet?.hosts.find((h) => h.environment.id === envId)?.environment;
    if (env?.effectivePublicHost) {
      return env.effectivePublicHost;
    }
    return this.browserHost;
  }

  envDisplayName(envId: string): string {
    const env =
      this.environments.find((e) => e.id === envId) ??
      this.fleet?.hosts.find((h) => h.environment.id === envId)?.environment;
    if (!env) return envId === "local" ? this.overview?.host.name || "Local Docker" : envId;
    if (env.kind === "local" && env.name === "Local Docker" && env.hostName) {
      return env.hostName;
    }
    return env.name;
  }

  get standaloneContainers(): ContainerSummary[] {
    return this.containers.filter((c) => !c.stack);
  }

  hasStaleContainer(stackName: string): boolean {
    return this.containers.some(
      (c) => c.stack === stackName && c.state === "running" && c.image.startsWith("sha256:"),
    );
  }

  hasFleetStaleContainer(host: FleetHostOverview, stackName: string): boolean {
    return (host.containers ?? []).some(
      (c) => c.stack === stackName && c.state === "running" && c.image.startsWith("sha256:"),
    );
  }

  get hostTotalCpuPct(): number {
    let sum = 0;
    for (const st of Object.values(this.statsByContainer)) {
      sum += st.cpuPct || 0;
    }
    const cpus = this.overview?.host.cpus || 1;
    return Math.min(100, sum / cpus);
  }

  get hostTotalMemUsage(): number {
    let sum = 0;
    for (const st of Object.values(this.statsByContainer)) {
      sum += st.memUsage || 0;
    }
    return sum;
  }

  get hostTotalMemPct(): number {
    const total = this.overview?.host.memoryBytes || 0;
    if (total <= 0) return 0;
    return Math.min(100, (this.hostTotalMemUsage / total) * 100);
  }

  getStackMetrics(stackName: string): StackMetrics {
    const matching = this.containers.filter((c) => c.stack === stackName);
    let cpuPct = 0;
    let memUsage = 0;
    let runningCount = 0;
    const links: EndpointLink[] = [];
    const seenUrls = new Set<string>();
    const targetHost = this.publicHostFor(this.envId);

    for (const c of matching) {
      if (c.state === "running") {
        runningCount++;
        const st = this.statsByContainer[c.id];
        cpuPct += st?.cpuPct ?? c.cpuPct ?? 0;
        memUsage += st?.memUsage ?? c.memUsage ?? 0;
      }
      for (const link of extractLinksFromContainer(c, targetHost)) {
        if (!seenUrls.has(link.url)) {
          seenUrls.add(link.url);
          links.push(link);
        }
      }
    }

    const hostMem = this.overview?.host.memoryBytes || 0;
    const memPct = hostMem > 0 ? Math.min(100, (memUsage / hostMem) * 100) : 0;

    return {
      cpuPct,
      memUsage,
      memPct,
      cpuHistory: this.stackCpuHistory[stackName] ?? (cpuPct > 0 ? [cpuPct] : []),
      memHistory: this.stackMemHistory[stackName] ?? (memPct > 0 ? [memPct] : []),
      memBytesHistory: this.stackMemBytesHistory[stackName] ?? (memUsage > 0 ? [memUsage] : []),
      runningCount,
      totalCount: matching.length,
      containers: matching,
      links,
    };
  }

  getFleetStackMetrics(host: FleetHostOverview, stackName: string): StackMetrics {
    const matching = (host.containers ?? []).filter((c) => c.stack === stackName);
    let cpuPct = 0;
    let memUsage = 0;
    let runningCount = 0;
    const links: EndpointLink[] = [];
    const seenUrls = new Set<string>();
    const targetHost = this.publicHostFor(host.environment.id);
    const matchingIds = new Set<string>();

    for (const c of matching) {
      matchingIds.add(c.id);
      if (c.state === "running") {
        runningCount++;
        cpuPct += c.cpuPct ?? 0;
        memUsage += c.memUsage ?? 0;
      }
      for (const link of extractLinksFromContainer(c, targetHost)) {
        if (!seenUrls.has(link.url)) {
          seenUrls.add(link.url);
          links.push(link);
        }
      }
    }

    const hostMem = host.overview?.host.memoryBytes || 0;
    const memPct = hostMem > 0 ? Math.min(100, (memUsage / hostMem) * 100) : 0;

    const cpuHistory: number[] = [];
    const memHistory: number[] = [];
    const memBytesHistory: number[] = [];

    if (host.statsHistory && host.statsHistory.length > 0 && matchingIds.size > 0) {
      for (const snap of host.statsHistory) {
        let sCpu = 0;
        let sMem = 0;
        for (const cid of matchingIds) {
          const st = snap[cid];
          if (!st) continue;
          sCpu += st.cpuPct || 0;
          sMem += st.memUsage || 0;
        }
        cpuHistory.push(sCpu);
        memBytesHistory.push(sMem);
        memHistory.push(hostMem > 0 ? Math.min(100, (sMem / hostMem) * 100) : 0);
      }
    }

    return {
      cpuPct,
      memUsage,
      memPct,
      cpuHistory: cpuHistory.length > 0 ? cpuHistory : cpuPct > 0 ? [cpuPct] : [],
      memHistory: memHistory.length > 0 ? memHistory : memPct > 0 ? [memPct] : [],
      memBytesHistory:
        memBytesHistory.length > 0 ? memBytesHistory : memUsage > 0 ? [memUsage] : [],
      runningCount,
      totalCount: matching.length,
      containers: matching,
      links,
    };
  }

  getFleetHostCpuPct(host: FleetHostOverview): number {
    let sum = 0;
    for (const c of host.containers ?? []) {
      if (c.state === "running") sum += c.cpuPct ?? 0;
    }
    const cpus = host.overview?.host.cpus || 1;
    return Math.min(100, sum / cpus);
  }

  getFleetHostMemUsage(host: FleetHostOverview): number {
    let sum = 0;
    for (const c of host.containers ?? []) {
      if (c.state === "running") sum += c.memUsage ?? 0;
    }
    return sum;
  }

  setStackViewMode(mode: "cards" | "list") {
    this.stackViewMode = mode;
    if (typeof window !== "undefined") {
      window.localStorage.setItem("docking_stack_view", mode);
    }
  }

  setTheme(mode: "dark" | "light") {
    this.theme = mode;
    if (typeof document !== "undefined") {
      document.documentElement.classList.toggle("dark", mode === "dark");
      document.body.classList.toggle("dark", mode === "dark");
      window.localStorage.setItem("docking_theme", mode);
    }
  }

  toggleTheme() {
    this.setTheme(this.theme === "dark" ? "light" : "dark");
  }

  private clearLiveStatsState() {
    this.statsByContainer = {};
    this.cpuHistoryByContainer = {};
    this.memHistoryByContainer = {};
    this.memBytesHistoryByContainer = {};
    this.netHistoryByContainer = {};
    this.diskHistoryByContainer = {};
    this.hostCpuHistory = [];
    this.hostMemHistory = [];
    this.stackCpuHistory = {};
    this.stackMemHistory = {};
    this.stackMemBytesHistory = {};
    this.recentEvents = [];
    this.rawStatsHistory = [];
  }

  private hydrateFromFleet(targetEnvId: string) {
    const cached = this.fleet?.hosts.find((h) => h.environment.id === targetEnvId);
    if (!cached) return;
    if (cached.overview) this.overview = cached.overview;
    this.stacks = cached.stacks ?? [];
    this.containers = cached.containers ?? [];
    if (cached.statsHistory && cached.statsHistory.length > 0) {
      this.recordStatsHistory(cached.statsHistory);
    }
  }

  async setConcreteHost(targetEnvId: string, forceRefresh = false) {
    const changed = this.activeConcreteEnvId !== targetEnvId;
    if (changed) {
      this.activeConcreteEnvId = targetEnvId;
      this.clearLiveStatsState();
      this.hydrateFromFleet(targetEnvId);
    }
    if (changed || this.sseEnvId !== targetEnvId || !this.eventSource) {
      this.connectSSE(targetEnvId);
    }
    if (changed || forceRefresh) {
      await this.refreshSingleHost(targetEnvId);
    }
  }

  async selectEnvironment(nextId: string) {
    if (nextId !== "all" && !this.environments.some((e) => e.id === nextId)) {
      return;
    }
    this.selectedEnvId = nextId;
    if (typeof window !== "undefined") {
      window.localStorage.setItem(SAVED_ENV_KEY, nextId);
    }

    if (nextId === "all") {
      if (this.route.page === "home") {
        this.disconnectSSE();
        if (!this.fleet) {
          void this.hydrateFleetProgressive();
        } else {
          void this.refreshFleet();
        }
        this.startFleetPolling();
      } else {
        void this.refreshFleet();
      }
      return;
    }

    this.stopFleetPolling();

    // If user was viewing a stack/container on another host, return to Overview on the new host
    if (
      (this.route.page === "stack-detail" || this.route.page === "container-detail") &&
      (this.route.envId || this.envId) !== nextId
    ) {
      this.route = { page: "home" };
    }
    await this.setConcreteHost(nextId, true);
  }

  navigate(next: RouteView) {
    this.commandPaletteOpen = false;

    if (next.page === "stack-detail" || next.page === "container-detail") {
      const targetEnv = next.envId || this.envId;
      const resolved: RouteView =
        next.page === "stack-detail"
          ? { page: "stack-detail", name: next.name, envId: targetEnv }
          : { page: "container-detail", id: next.id, envId: targetEnv };
      this.route = resolved;
      this.stopFleetPolling();
      void this.setConcreteHost(targetEnv, false);
      return;
    }

    this.route = next;

    if (next.page === "home") {
      if (this.isAllHosts) {
        this.disconnectSSE();
        void this.refreshFleet();
        this.startFleetPolling();
      } else {
        this.stopFleetPolling();
        void this.setConcreteHost(this.activeConcreteEnvId, false);
      }
      return;
    }

    // System or Settings: keep active concrete host connected
    this.stopFleetPolling();
    void this.setConcreteHost(this.activeConcreteEnvId, false);
  }

  private opKey(stackName: string, envId = this.envId): string {
    return `${envId}:${stackName}`;
  }

  setStackOperation(stackName: string, opId: string, label: string, envId = this.envId) {
    const key = this.opKey(stackName, envId);
    this.operationsByStack = {
      ...this.operationsByStack,
      [key]: { id: opId, envId, label, startedAt: Date.now() },
    };
  }

  getStackOperation(
    stackName: string,
    envId = this.envId,
  ): { id: string; envId: string; label: string; startedAt: number } | null {
    return this.operationsByStack[this.opKey(stackName, envId)] ?? null;
  }

  clearStackOperation(stackName: string, opId?: string, envId = this.envId) {
    const key = this.opKey(stackName, envId);
    const existing = this.operationsByStack[key];
    if (!existing) return;
    if (opId && existing.id !== opId) return;
    const next = { ...this.operationsByStack };
    delete next[key];
    this.operationsByStack = next;
  }

  get anySecurityScanRunning(): boolean {
    return Object.values(this.securityScanOpsByEnv).some((op) => op.running);
  }

  getSecurityScanOp(envId = this.envId): SecurityScanOp | null {
    return this.securityScanOpsByEnv[envId] ?? null;
  }

  setSecurityScanOp(id: string, label: string, running = true, envId = this.envId) {
    const existing = this.securityScanOpsByEnv[envId];
    if (existing && existing.id === id) {
      if (existing.label === label && existing.running === running) return;
      this.securityScanOpsByEnv = {
        ...this.securityScanOpsByEnv,
        [envId]: { ...existing, label, running },
      };
      this.syncSecurityScanWatcher();
      return;
    }
    this.securityScanOpsByEnv = {
      ...this.securityScanOpsByEnv,
      [envId]: { id, envId, label, running, startedAt: Date.now() },
    };
    this.syncSecurityScanWatcher();
  }

  markSecurityScanDone(id: string, envId?: string) {
    const targets = envId ? [envId] : Object.keys(this.securityScanOpsByEnv);
    for (const key of targets) {
      const op = this.securityScanOpsByEnv[key];
      if (op && op.id === id && op.running) {
        this.securityScanOpsByEnv = {
          ...this.securityScanOpsByEnv,
          [key]: { ...op, running: false },
        };
      }
    }
    this.syncSecurityScanWatcher();
  }

  clearSecurityScanOp(id?: string, envId?: string) {
    const targets = envId ? [envId] : Object.keys(this.securityScanOpsByEnv);
    let next: Record<string, SecurityScanOp> | null = null;
    for (const key of targets) {
      const op = this.securityScanOpsByEnv[key];
      if (!op) continue;
      if (id && op.id !== id) continue;
      if (!next) next = { ...this.securityScanOpsByEnv };
      delete next[key];
    }
    if (next) {
      this.securityScanOpsByEnv = next;
    }
    this.syncSecurityScanWatcher();
  }

  private stopSecurityScanWatcher() {
    if (this.scanWatchTimer) {
      clearInterval(this.scanWatchTimer);
      this.scanWatchTimer = null;
    }
  }

  private syncSecurityScanWatcher() {
    if (!this.anySecurityScanRunning && !this.anyImageOpRunning) {
      this.stopSecurityScanWatcher();
      return;
    }
    if (this.scanWatchTimer) return;

    this.scanWatchTimer = setInterval(() => {
      if (typeof document !== "undefined" && document.hidden) return;
      const runningScans = Object.values(this.securityScanOpsByEnv).filter((op) => op.running);
      const runningImgs = Object.values(this.imageOpsByEnv).filter((op) => op.running);
      if (runningScans.length === 0 && runningImgs.length === 0) {
        this.stopSecurityScanWatcher();
        return;
      }
      for (const op of runningScans) {
        const viewingThisHostSecurity =
          this.route.page === "system" &&
          this.route.tab === "security" &&
          this.activeConcreteEnvId === op.envId;
        if (viewingThisHostSecurity) continue;

        void api
          .getOperation(op.id, op.envId)
          .then((res) => {
            if (res.operation.status !== "running") {
              const nowViewing =
                this.route.page === "system" &&
                this.route.tab === "security" &&
                this.activeConcreteEnvId === op.envId;
              if (nowViewing) {
                this.markSecurityScanDone(op.id, op.envId);
              } else {
                this.clearSecurityScanOp(op.id, op.envId);
              }
            }
          })
          .catch((err) => {
            if (err instanceof Error && /not found|404/i.test(err.message)) {
              this.clearSecurityScanOp(op.id, op.envId);
            }
          });
      }
      for (const op of runningImgs) {
        const viewingThisHostImages =
          this.route.page === "system" &&
          this.route.tab === "images" &&
          this.activeConcreteEnvId === op.envId;
        if (viewingThisHostImages) continue;

        void api
          .getOperation(op.id, op.envId)
          .then((res) => {
            if (res.operation.status !== "running") {
              const nowViewing =
                this.route.page === "system" &&
                this.route.tab === "images" &&
                this.activeConcreteEnvId === op.envId;
              if (nowViewing) {
                this.markImageOpDone(op.id, op.envId);
              } else {
                this.clearImageOp(op.id, op.envId);
              }
            }
          })
          .catch((err) => {
            if (err instanceof Error && /not found|404/i.test(err.message)) {
              this.clearImageOp(op.id, op.envId);
            }
          });
      }
    }, 4000);
  }

  get anyImageOpRunning(): boolean {
    return Object.values(this.imageOpsByEnv).some((op) => op.running);
  }

  get anyImageScanRunning(): boolean {
    return Object.values(this.imageOpsByEnv).some((op) => op.running && op.label.startsWith("scan"));
  }

  getImageOp(envId = this.envId): SecurityScanOp | null {
    return this.imageOpsByEnv[envId] ?? null;
  }

  setImageOp(id: string, label: string, running = true, envId = this.envId) {
    const existing = this.imageOpsByEnv[envId];
    if (existing && existing.id === id) {
      if (existing.label === label && existing.running === running) return;
      this.imageOpsByEnv = {
        ...this.imageOpsByEnv,
        [envId]: { ...existing, label, running },
      };
      this.syncSecurityScanWatcher();
      return;
    }
    this.imageOpsByEnv = {
      ...this.imageOpsByEnv,
      [envId]: { id, envId, label, running, startedAt: Date.now() },
    };
    this.syncSecurityScanWatcher();
  }

  markImageOpDone(id: string, envId?: string) {
    const targets = envId ? [envId] : Object.keys(this.imageOpsByEnv);
    for (const key of targets) {
      const op = this.imageOpsByEnv[key];
      if (op && op.id === id && op.running) {
        this.imageOpsByEnv = {
          ...this.imageOpsByEnv,
          [key]: { ...op, running: false },
        };
      }
    }
    this.syncSecurityScanWatcher();
  }

  clearImageOp(id?: string, envId?: string) {
    const targets = envId ? [envId] : Object.keys(this.imageOpsByEnv);
    let next: Record<string, SecurityScanOp> | null = null;
    for (const key of targets) {
      const op = this.imageOpsByEnv[key];
      if (!op) continue;
      if (id && op.id !== id) continue;
      if (!next) next = { ...this.imageOpsByEnv };
      delete next[key];
    }
    if (next) {
      this.imageOpsByEnv = next;
    }
    this.syncSecurityScanWatcher();
  }

  confirm(options: ConfirmOptions): Promise<boolean> {
    if (this.confirmResolver) {
      this.confirmResolver(false);
      this.confirmResolver = null;
    }
    this.confirmDialog = options;
    return new Promise<boolean>((resolve) => {
      this.confirmResolver = resolve;
    });
  }

  resolveConfirm(accepted: boolean) {
    const resolve = this.confirmResolver;
    this.confirmResolver = null;
    this.confirmDialog = null;
    resolve?.(accepted);
  }

  async loadEnvironments(applySavedDefault = false, probe = true) {
    try {
      const res = await api.listEnvironments(probe);
      const prevById = new Map(this.environments.map((e) => [e.id, e]));
      const nextProbing = { ...this.envProbingById };
      this.environments = (res.environments ?? []).map((env) => {
        const prev = prevById.get(env.id);
        if (probe) {
          delete nextProbing[env.id];
        } else if (env.kind === "remote") {
          if (!prev) {
            nextProbing[env.id] = true;
          } else if (!env.connected && prev.connected) {
            // `probe=false` skips remote network probes and leaves remote `connected` as false;
            // preserve our last-known live connectivity instead of flashing remote hosts red.
            return {
              ...env,
              connected: prev.connected,
              hostName: env.hostName || prev.hostName,
              dockerVersion: env.dockerVersion || prev.dockerVersion,
              dockingVersion: env.dockingVersion || prev.dockingVersion,
              latencyMs: env.latencyMs ?? prev.latencyMs,
              stacksMountIssue: env.stacksMountIssue ?? prev.stacksMountIssue,
            };
          } else if (!env.connected && prev.error) {
            return { ...env, error: prev.error };
          }
        }
        return env;
      });
      this.envProbingById = nextProbing;
    } catch {
      return;
    }

    if (this.environments.length <= 1) {
      this.selectedEnvId = "local";
      this.activeConcreteEnvId = "local";
      this.fleet = null;
      this.stopFleetPolling();
      return;
    }

    if (applySavedDefault) {
      let desired = "all"; // Default to All Hosts once >1 host exists
      if (typeof window !== "undefined") {
        const saved = window.localStorage.getItem(SAVED_ENV_KEY);
        if (saved === "all" || (saved && this.environments.some((e) => e.id === saved))) {
          desired = saved;
        }
      }
      this.selectedEnvId = desired;
      this.activeConcreteEnvId = desired === "all" ? "local" : desired;
    } else {
      if (
        this.selectedEnvId !== "all" &&
        !this.environments.some((e) => e.id === this.selectedEnvId)
      ) {
        this.selectedEnvId = "all";
      }
      if (!this.environments.some((e) => e.id === this.activeConcreteEnvId)) {
        this.activeConcreteEnvId = "local";
      }
    }
  }

  private applyFleetHostUpdate(
    envId: string,
    updater: (existing: FleetHostOverview) => FleetHostOverview,
  ) {
    if (!this.fleet) return;
    const idx = this.fleet.hosts.findIndex((h) => h.environment.id === envId);
    if (idx < 0) return;
    const nextHosts = this.fleet.hosts.map((h, i) => (i === idx ? updater(h) : h));
    this.fleet = {
      totals: this.computeFleetTotals(nextHosts),
      hosts: nextHosts,
    };
    const updatedEnv = nextHosts[idx].environment;
    if (this.environments.some((e) => e.id === envId)) {
      this.environments = this.environments.map((e) => (e.id === envId ? updatedEnv : e));
    }
  }

  /**
   * Seeds the fleet immediately from DB-backed environments and fetches each host's
   * snapshot independently in parallel so healthy hosts render without waiting on
   * unreachable remote hosts.
   */
  async hydrateFleetProgressive() {
    if (!this.hasMultipleHosts || !this.user) return;
    const startEpoch = this.fleetEpoch;

    if (!this.fleet) {
      const seedHosts: FleetHostOverview[] = this.environments.map((env) => ({
        environment: env,
        overview: null,
        stacks: [],
        containers: [],
      }));
      this.fleet = {
        totals: this.computeFleetTotals(seedHosts),
        hosts: seedHosts,
      };
    }

    const targets = [...this.environments];
    const nextProbing = { ...this.envProbingById };
    for (const env of targets) {
      const existing = this.fleet.hosts.find((h) => h.environment.id === env.id);
      if (!existing?.overview && !existing?.environment.connected) {
        nextProbing[env.id] = true;
      }
    }
    this.envProbingById = nextProbing;
    this.fleetLoading = true;

    let remaining = targets.length;
    const finishOne = (envId: string) => {
      if (this.fleetEpoch === startEpoch) {
        this.setEnvProbing(envId, false);
      }
      remaining--;
      if (remaining <= 0 && this.fleetEpoch === startEpoch) {
        this.fleetLoading = false;
      }
    };

    for (const env of targets) {
      void api
        .envSnapshot(env.id)
        .then((snap) => {
          if (!this.user || this.fleetEpoch !== startEpoch) return;
          const hostConnected = Boolean(snap.overview?.host?.connected);
          if (hostConnected) {
            this.fleetMissCounts[env.id] = 0;
          }
          if (env.id === "local" && snap.overview?.build) {
            this.localBuild = snap.overview.build;
          }
          this.applyFleetHostUpdate(env.id, (existing) => ({
            environment: {
              ...existing.environment,
              connected: hostConnected,
              hostName: snap.overview?.host?.name || existing.environment.hostName,
              dockerVersion:
                snap.overview?.host?.dockerVersion || existing.environment.dockerVersion,
              dockingVersion:
                snap.overview?.build?.version || existing.environment.dockingVersion,
              error: snap.overview?.host?.error || "",
              stacksMountIssue:
                snap.overview?.host?.stacksMountIssue ?? existing.environment.stacksMountIssue,
            },
            overview: snap.overview,
            stacks: snap.stacks ?? [],
            containers: snap.containers ?? [],
            statsHistory: snap.statsHistory,
          }));
          finishOne(env.id);
        })
        .catch((err) => {
          if (!this.user || this.fleetEpoch !== startEpoch) return;
          const msg = err instanceof Error ? err.message : "Host unreachable";
          this.applyFleetHostUpdate(env.id, (existing) => {
            if (this.isEnvRestarting(env.id)) {
              return {
                ...existing,
                environment: {
                  ...existing.environment,
                  connected: false,
                  error: "",
                },
              };
            }
            return {
              ...existing,
              environment: {
                ...existing.environment,
                connected: false,
                error: msg,
              },
            };
          });
          finishOne(env.id);
        });
    }
  }

  async refreshFleet() {
    if (!this.hasMultipleHosts) return;
    this.fleetLoading = true;
    try {
      const data = await api.fleetOverview();
      if (!this.user) return;
      this.fleetEpoch++;
      // Preserve last-known state for hosts that are mid-restart, or that suffer
      // a single transient probe timeout (e.g. while running heavy Grype scans).
      if (data.hosts) {
        const prevById = new Map((this.fleet?.hosts ?? []).map((h) => [h.environment.id, h]));
        data.hosts = data.hosts.map((h) => {
          const id = h.environment.id;
          const prev = prevById.get(id);
          if (h.environment.connected) {
            this.fleetMissCounts[id] = 0;
            return h;
          }
          if (prev && this.isEnvRestarting(id)) {
            return {
              ...prev,
              environment: {
                ...h.environment,
                connected: false,
                error: "",
              },
            };
          }
          const misses = (this.fleetMissCounts[id] ?? 0) + 1;
          this.fleetMissCounts[id] = misses;
          if (prev && prev.environment.connected && misses < 2) {
            return prev;
          }
          return h;
        });
        this.clearProbingFor(data.hosts.map((h) => h.environment.id));
        data.totals = this.computeFleetTotals(data.hosts);
      }
      this.fleet = data;
      // Keep environments list fresh with latest live status from fleet
      if (data.hosts && data.hosts.length > 0) {
        this.environments = data.hosts.map((h) => h.environment);
        const localHost = data.hosts.find((h) => h.environment.id === "local");
        if (localHost?.overview?.build) {
          this.localBuild = localHost.overview.build;
        }
      }
    } catch {
      // ignore transient errors
    } finally {
      this.fleetLoading = false;
    }
  }

  private startFleetPolling() {
    this.stopFleetPolling();
    if (!this.hasMultipleHosts) return;

    this.fleetTimer = setInterval(() => {
      if (typeof document !== "undefined" && document.hidden) return;
      if (this.isAllHosts && this.route.page === "home") {
        void this.refreshFleet();
      }
    }, FLEET_POLL_MS);

    if (typeof document !== "undefined") {
      const onVis = () => {
        if (!document.hidden && this.isAllHosts && this.route.page === "home") {
          void this.refreshFleet();
        }
      };
      this.fleetVisHandler = onVis;
      document.addEventListener("visibilitychange", onVis);
    }
  }

  private stopFleetPolling() {
    if (this.fleetTimer) {
      clearInterval(this.fleetTimer);
      this.fleetTimer = null;
    }
    if (this.fleetVisHandler && typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", this.fleetVisHandler);
      this.fleetVisHandler = null;
    }
  }

  async bootstrapAfterAuth() {
    await this.loadEnvironments(true, false);
    if (this.hasMultipleHosts) {
      if (this.isAllHosts) {
        void this.hydrateFleetProgressive();
        void this.refreshSingleHost(this.activeConcreteEnvId);
        this.startFleetPolling();
      } else {
        void this.refreshSingleHost(this.activeConcreteEnvId);
        this.connectSSE(this.activeConcreteEnvId);
        void this.refreshFleet(); // Populate command palette across all hosts
      }
    } else {
      void this.refreshSingleHost("local");
      this.connectSSE("local");
    }
  }

  async initAuth() {
    this.authLoading = true;
    try {
      const status = await api.authStatus();
      this.agentMode = Boolean(status.agentMode);
      this.needsSetup = status.needsSetup;
      this.hasPasskeys = Boolean(status.hasPasskeys);
      this.user = status.authenticated ? status.user : null;
      if (this.user) {
        await this.bootstrapAfterAuth();
      }
    } finally {
      this.authLoading = false;
    }
  }

  async onAuthenticated(user: User) {
    this.user = user;
    this.needsSetup = false;
    await this.bootstrapAfterAuth();
  }

  async logout() {
    this.disconnectSSE();
    this.stopFleetPolling();
    this.stopSecurityScanWatcher();
    for (const id of Object.keys(this.remoteReloadTimers)) {
      this.clearRemoteRestart(id);
    }
    await api.logout();
    this.user = null;
    this.environments = [];
    this.fleet = null;
    this.fleetLoading = false;
    this.envProbingById = {};
    this.fleetEpoch++;
    this.selectedEnvId = "local";
    this.activeConcreteEnvId = "local";
    this.stacks = [];
    this.containers = [];
    this.overview = null;
    this.securityScanOpsByEnv = {};
    this.imageOpsByEnv = {};
    this.operationsByStack = {};
    this.fleetMissCounts = {};
  }

  async refreshAll() {
    if (this.isAllHosts && this.route.page === "home") {
      await this.refreshFleet();
      return;
    }
    await this.refreshSingleHost(this.activeConcreteEnvId);
    if (this.hasMultipleHosts) {
      void this.refreshFleet();
    }
  }

  async refreshSingleHost(targetEnvId = this.activeConcreteEnvId) {
    const seq = ++this.refreshSeq;
    const reqStartedAt = Date.now();
    const [ov, st, ct, sec, ops] = await Promise.allSettled([
      api.overview(targetEnvId),
      api.listStacks(targetEnvId),
      api.listContainers(targetEnvId),
      api.securityStatus(targetEnvId),
      api.listOperations(targetEnvId),
    ]);
    // Discard stale responses if user switched hosts mid-flight
    if (targetEnvId !== this.activeConcreteEnvId || seq < this.refreshSeq) return;

    if (ov.status === "fulfilled") {
      this.overview = ov.value;
      if (targetEnvId === "local" && ov.value.build) {
        this.localBuild = ov.value.build;
      }
      // If a direct host overview succeeded, keep its environment status green
      // even when fleet polling is paused on System / Settings views.
      if (ov.value.host?.connected) {
        this.fleetMissCounts[targetEnvId] = 0;
        this.setEnvProbing(targetEnvId, false);
        const idx = this.environments.findIndex((e) => e.id === targetEnvId);
        if (idx >= 0 && !this.environments[idx].connected) {
          this.environments = this.environments.map((e) =>
            e.id === targetEnvId
              ? {
                  ...e,
                  connected: true,
                  error: "",
                  hostName: ov.value.host.name || e.hostName,
                  dockerVersion: ov.value.host.dockerVersion || e.dockerVersion,
                  dockingVersion: ov.value.build?.version || e.dockingVersion,
                }
              : e,
          );
        }
      }
    }
    if (st.status === "fulfilled") this.stacks = st.value.stacks ?? [];
    if (ct.status === "fulfilled") {
      this.containers = ct.value.containers ?? [];
    }
    if (sec.status === "fulfilled") {
      this.safePullEnabled = sec.value.policy.safePullEnabled;
      this.scannerEngine = sec.value.policy.scannerEngine;
    }
    if (ops.status === "fulfilled") {
      const envOps = ops.value.operations ?? [];
      const onSecurityTab = this.route.page === "system" && this.route.tab === "security";
      const runningScanAll = envOps.find((o) => o.action === "scan-all" && o.status === "running");
      const currentScan = this.getSecurityScanOp(targetEnvId);
      if (runningScanAll) {
        this.setSecurityScanOp(runningScanAll.id, "scan · all in-use images", true, targetEnvId);
      } else if (currentScan?.running && reqStartedAt >= currentScan.startedAt) {
        const match = envOps.find((o) => o.id === currentScan.id);
        if (!match || match.status !== "running") {
          if (onSecurityTab) {
            this.markSecurityScanDone(currentScan.id, targetEnvId);
          } else {
            this.clearSecurityScanOp(currentScan.id, targetEnvId);
          }
        }
      }

      const onImagesTab = this.route.page === "system" && this.route.tab === "images";
      const runningImgOp = envOps.find(
        (o) => (o.action === "scan-image" || o.action === "pull-image") && o.status === "running",
      );
      const currentImgOp = this.getImageOp(targetEnvId);
      if (runningImgOp) {
        const prefix = runningImgOp.action === "scan-image" ? "scan" : "pull";
        this.setImageOp(runningImgOp.id, `${prefix} · ${runningImgOp.target}`, true, targetEnvId);
      } else if (currentImgOp?.running && reqStartedAt >= currentImgOp.startedAt) {
        const match = envOps.find((o) => o.id === currentImgOp.id);
        if (!match || match.status !== "running") {
          if (onImagesTab) {
            this.markImageOpDone(currentImgOp.id, targetEnvId);
          } else {
            this.clearImageOp(currentImgOp.id, targetEnvId);
          }
        }
      }
    }
  }

  scheduleRefresh() {
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    this.refreshTimer = setTimeout(() => {
      void this.refreshAll();
    }, 350);
  }

  private recordStatsHistory(history: Record<string, ContainerStats>[]) {
    if (!Array.isArray(history) || history.length === 0) return;
    const trimmed = history.slice(-MAX_HISTORY);
    this.rawStatsHistory = trimmed;

    this.cpuHistoryByContainer = {};
    this.memHistoryByContainer = {};
    this.memBytesHistoryByContainer = {};
    this.netHistoryByContainer = {};
    this.diskHistoryByContainer = {};
    this.hostCpuHistory = [];
    this.hostMemHistory = [];
    this.stackCpuHistory = {};
    this.stackMemHistory = {};
    this.stackMemBytesHistory = {};

    for (const snap of trimmed) {
      this.applyStatsSample(snap);
    }
  }

  private recordStatsSample(statsMap: Record<string, ContainerStats>) {
    this.rawStatsHistory =
      this.rawStatsHistory.length >= MAX_HISTORY
        ? [...this.rawStatsHistory.slice(-(MAX_HISTORY - 1)), statsMap]
        : [...this.rawStatsHistory, statsMap];
    this.applyStatsSample(statsMap);
  }

  private applyStatsSample(statsMap: Record<string, ContainerStats>) {
    this.statsByContainer = statsMap;

    const nextCpuHist = { ...this.cpuHistoryByContainer };
    const nextMemHist = { ...this.memHistoryByContainer };
    const nextMemBytesHist = { ...this.memBytesHistoryByContainer };
    const nextNetHist = { ...this.netHistoryByContainer };
    const nextDiskHist = { ...this.diskHistoryByContainer };

    let totalCpu = 0;
    let totalMem = 0;

    for (const [cid, st] of Object.entries(statsMap)) {
      nextCpuHist[cid] = pushHistory(nextCpuHist[cid], st.cpuPct || 0);
      nextMemHist[cid] = pushHistory(nextMemHist[cid], st.memPct || 0);
      nextMemBytesHist[cid] = pushHistory(nextMemBytesHist[cid], st.memUsage || 0);
      nextNetHist[cid] = pushHistory(nextNetHist[cid], st.netBytesPerSec || 0);
      nextDiskHist[cid] = pushHistory(nextDiskHist[cid], st.diskBytesPerSec || 0);
      totalCpu += st.cpuPct || 0;
      totalMem += st.memUsage || 0;
    }

    this.cpuHistoryByContainer = nextCpuHist;
    this.memHistoryByContainer = nextMemHist;
    this.memBytesHistoryByContainer = nextMemBytesHist;
    this.netHistoryByContainer = nextNetHist;
    this.diskHistoryByContainer = nextDiskHist;

    const cpus = this.overview?.host.cpus || 1;
    const hostMem = this.overview?.host.memoryBytes || 0;
    this.hostCpuHistory = pushHistory(this.hostCpuHistory, Math.min(100, totalCpu / cpus));
    this.hostMemHistory = pushHistory(
      this.hostMemHistory,
      hostMem > 0 ? Math.min(100, (totalMem / hostMem) * 100) : 0,
    );

    const stackCpu: Record<string, number> = {};
    const stackMem: Record<string, number> = {};
    for (const c of this.containers) {
      if (!c.stack || c.state !== "running") continue;
      const st = statsMap[c.id];
      if (!st) continue;
      stackCpu[c.stack] = (stackCpu[c.stack] ?? 0) + (st.cpuPct || 0);
      stackMem[c.stack] = (stackMem[c.stack] ?? 0) + (st.memUsage || 0);
    }

    const nextStackCpuHist = { ...this.stackCpuHistory };
    const nextStackMemHist = { ...this.stackMemHistory };
    const nextStackMemBytesHist = { ...this.stackMemBytesHistory };
    for (const s of this.stacks) {
      const cpuVal = stackCpu[s.name] ?? 0;
      const memBytesVal = stackMem[s.name] ?? 0;
      const memPctVal = hostMem > 0 ? Math.min(100, (memBytesVal / hostMem) * 100) : 0;
      nextStackCpuHist[s.name] = pushHistory(nextStackCpuHist[s.name], cpuVal);
      nextStackMemHist[s.name] = pushHistory(nextStackMemHist[s.name], memPctVal);
      nextStackMemBytesHist[s.name] = pushHistory(nextStackMemBytesHist[s.name], memBytesVal);
    }
    this.stackCpuHistory = nextStackCpuHist;
    this.stackMemHistory = nextStackMemHist;
    this.stackMemBytesHistory = nextStackMemBytesHist;
  }

  beginSelfReload(oldBootId?: string, broadcast = true) {
    const targetOldBootId = oldBootId || this.localBuild?.bootId || "";
    if (broadcast && this.sseChannel && this.sseEnvId === "local") {
      try {
        this.sseChannel.postMessage({
          type: "self.reloading",
          bootId: targetOldBootId,
        } satisfies SSEBroadcastMessage);
      } catch {
        // ignore closed channel
      }
    }
    if (this.selfReloadPolling) return;
    this.selfReloadPolling = true;
    this.selfRestarting = true;
    this.selfRestartMessage =
      "Docking is restarting into the new container — waiting for it to become healthy…";

    const startedAt = Date.now();
    let sawDown = false;

    const poll = async () => {
      try {
        const res = await api.health();
        const bootChanged = Boolean(targetOldBootId && res.bootId && res.bootId !== targetOldBootId);
        if (bootChanged || sawDown) {
          this.selfRestartMessage = "New container is healthy — reloading…";
          if (typeof window !== "undefined") {
            window.location.reload();
          }
          return;
        }
      } catch {
        sawDown = true;
        this.selfRestartMessage =
          "Container is restarting — waiting for the new version to respond…";
      }

      if (Date.now() - startedAt > 120_000) {
        this.selfReloadPolling = false;
        this.selfRestarting = false;
        this.selfRestartMessage = "";
        return;
      }
      this.selfReloadTimer = setTimeout(() => void poll(), 500);
    };

    this.selfReloadTimer = setTimeout(() => void poll(), 600);
  }

  get activeRemoteRestarts(): RemoteRestartState[] {
    return Object.values(this.restartingEnvs);
  }

  getEnvRestart(envId: string): RemoteRestartState | null {
    return this.restartingEnvs[envId] ?? null;
  }

  isEnvRestarting(envId: string): boolean {
    const st = this.restartingEnvs[envId];
    return Boolean(
      st && (st.phase === "updating" || st.phase === "restarting" || st.phase === "reconnecting"),
    );
  }

  private clearRemoteRestart(envId: string) {
    if (this.remoteReloadTimers[envId]) {
      clearTimeout(this.remoteReloadTimers[envId]);
      delete this.remoteReloadTimers[envId];
    }
    this.remoteReloadPolling.delete(envId);
    if (this.restartingEnvs[envId]) {
      const next = { ...this.restartingEnvs };
      delete next[envId];
      this.restartingEnvs = next;
    }
  }

  // Starts background tracking the moment a remote agent self-update is kicked off,
  // so rapid-fire updates across multiple hosts keep tracking even after you navigate
  // away to another host before the pull finishes and `self.reloading` fires.
  beginRemoteSelfUpdate(envId: string, opId: string, oldBootId?: string) {
    if (!envId || envId === "local") return;
    if (this.remoteReloadPolling.has(envId)) return;

    const fleetBoot =
      this.fleet?.hosts.find((h) => h.environment.id === envId)?.overview?.build?.bootId || "";
    const activeBoot =
      envId === this.activeConcreteEnvId ? (this.overview?.build?.bootId || "") : "";
    const targetOldBootId = oldBootId || activeBoot || fleetBoot || "";

    if (this.remoteReloadTimers[envId]) {
      clearTimeout(this.remoteReloadTimers[envId]);
      delete this.remoteReloadTimers[envId];
    }

    const hostName = this.envDisplayName(envId);
    const startedAt = Date.now();
    this.restartingEnvs = {
      ...this.restartingEnvs,
      [envId]: {
        envId,
        hostName,
        phase: "updating",
        message: `Updating Docking agent on ${hostName}…`,
        oldBootId: targetOldBootId,
        startedAt,
      },
    };

    const pollOp = async () => {
      // Stop if beginRemoteReload already took over or state was cleared
      if (this.restartingEnvs[envId]?.phase !== "updating" || this.remoteReloadPolling.has(envId)) {
        return;
      }
      try {
        const res = await api.getOperation(opId, envId);
        if (this.restartingEnvs[envId]?.phase !== "updating" || this.remoteReloadPolling.has(envId)) {
          return;
        }
        const meta = res.operation.metadata as { selfUpdate?: boolean; bootId?: string } | undefined;
        if (meta?.selfUpdate) {
          this.beginRemoteReload(envId, meta.bootId || targetOldBootId, true);
          return;
        }
        if (res.operation.status === "failed" || res.operation.status === "blocked") {
          this.clearRemoteRestart(envId);
          return;
        }
        if (res.operation.status === "succeeded") {
          // Operation finished without selfUpdate metadata (e.g. already up-to-date or older agent)
          this.clearRemoteRestart(envId);
          void this.loadEnvironments(false);
          if (this.hasMultipleHosts) void this.refreshFleet();
          return;
        }
      } catch (err) {
        if (this.restartingEnvs[envId]?.phase !== "updating" || this.remoteReloadPolling.has(envId)) {
          return;
        }
        // 404 means the agent already restarted into a new process (in-memory ops map reset),
        // and any network/502 error means the agent is mid-restart. Transition cleanly to reload polling!
        void err;
        this.beginRemoteReload(envId, targetOldBootId, true);
        return;
      }

      if (Date.now() - startedAt > 300_000) {
        this.clearRemoteRestart(envId);
        return;
      }
      this.remoteReloadTimers[envId] = setTimeout(() => void pollOp(), 1200);
    };

    this.remoteReloadTimers[envId] = setTimeout(() => void pollOp(), 1200);
  }

  beginRemoteReload(envId: string, oldBootId?: string, broadcast = true) {
    if (!envId || envId === "local") {
      this.beginSelfReload(oldBootId, broadcast);
      return;
    }

    const fleetBoot =
      this.fleet?.hosts.find((h) => h.environment.id === envId)?.overview?.build?.bootId || "";
    const activeBoot =
      envId === this.activeConcreteEnvId ? (this.overview?.build?.bootId || "") : "";
    const targetOldBootId = oldBootId || activeBoot || fleetBoot || "";

    if (broadcast && this.sseChannel && this.sseEnvId === envId) {
      try {
        this.sseChannel.postMessage({
          type: "self.reloading",
          envId,
          bootId: targetOldBootId,
        } satisfies SSEBroadcastMessage);
      } catch {
        // ignore closed channel
      }
    }

    if (this.remoteReloadPolling.has(envId)) return;
    this.remoteReloadPolling.add(envId);

    if (this.remoteReloadTimers[envId]) {
      clearTimeout(this.remoteReloadTimers[envId]);
      delete this.remoteReloadTimers[envId];
    }

    const hostName = this.envDisplayName(envId);
    const startedAt = Date.now();
    this.restartingEnvs = {
      ...this.restartingEnvs,
      [envId]: {
        envId,
        hostName,
        phase: "restarting",
        message: `Restarting Docking agent on ${hostName} — waiting for the new container…`,
        oldBootId: targetOldBootId,
        startedAt,
      },
    };

    let sawDown = false;

    const poll = async () => {
      if (!this.remoteReloadPolling.has(envId)) return;
      try {
        const res = await api.overview(envId);
        const bootChanged = Boolean(
          targetOldBootId && res.build?.bootId && res.build.bootId !== targetOldBootId,
        );
        if (res.host?.connected && (bootChanged || sawDown)) {
          this.remoteReloadPolling.delete(envId);
          const version = res.build?.version || "";
          this.restartingEnvs = {
            ...this.restartingEnvs,
            [envId]: {
              envId,
              hostName,
              phase: "recovered",
              message: `${hostName} is back online${version ? ` (${version})` : ""}`,
              oldBootId: targetOldBootId,
              newVersion: version || undefined,
              startedAt,
            },
          };

          if (envId === this.activeConcreteEnvId) {
            this.connectSSE(envId);
          }
          void this.loadEnvironments(false);
          void this.refreshAll();
          if (this.hasMultipleHosts) {
            void this.refreshFleet();
          }

          this.remoteReloadTimers[envId] = setTimeout(() => {
            this.clearRemoteRestart(envId);
          }, 4500);
          return;
        }
      } catch {
        sawDown = true;
        if (this.restartingEnvs[envId]) {
          this.restartingEnvs = {
            ...this.restartingEnvs,
            [envId]: {
              ...this.restartingEnvs[envId],
              phase: "reconnecting",
              message: `Waiting for ${hostName} to come back online…`,
            },
          };
        }
      }

      if (Date.now() - startedAt > 120_000) {
        this.clearRemoteRestart(envId);
        void this.loadEnvironments(false);
        if (this.hasMultipleHosts) {
          void this.refreshFleet();
        }
        return;
      }

      this.remoteReloadTimers[envId] = setTimeout(() => void poll(), 1000);
    };

    this.remoteReloadTimers[envId] = setTimeout(() => void poll(), 800);
  }

  private handleDockerEvent(evt: DockerEvent) {
    if (evt.action.startsWith("exec_")) return;
    if (evt.action === "health_status: healthy") {
      const existing = this.containers.find((c) => c.id === evt.actorId);
      if (existing?.health === "healthy") return;
    }
    this.recentEvents = [evt, ...this.recentEvents].slice(0, 40);
    if (evt.type === "container" || evt.type === "image") {
      this.scheduleRefresh();
    }
  }

  private openDirectEventSource(envId: string, channel: BroadcastChannel | null, gen: number) {
    if (this.eventSource) {
      this.eventSource.close();
      this.eventSource = null;
    }
    const es = new EventSource(`/api/v1/environments/${encodeURIComponent(envId)}/events`);
    this.eventSource = es;

    es.addEventListener("connected", () => {
      if (this.sseGeneration !== gen) return;
      this.sseConnected = true;
      channel?.postMessage({ type: "status", connected: true } satisfies SSEBroadcastMessage);
    });

    es.addEventListener("stats.history", (e: MessageEvent) => {
      if (this.sseGeneration !== gen) return;
      try {
        const history = JSON.parse(e.data) as Record<string, ContainerStats>[];
        this.recordStatsHistory(history);
        channel?.postMessage({
          type: "stats.history",
          payload: history,
        } satisfies SSEBroadcastMessage);
      } catch {
        // ignore parse errors
      }
    });

    es.addEventListener("stats", (e: MessageEvent) => {
      if (this.sseGeneration !== gen) return;
      try {
        const statsMap = JSON.parse(e.data) as Record<string, ContainerStats>;
        this.recordStatsSample(statsMap);
        channel?.postMessage({ type: "stats", payload: statsMap } satisfies SSEBroadcastMessage);
      } catch {
        // ignore parse errors
      }
    });

    es.addEventListener("docker.event", (e: MessageEvent) => {
      if (this.sseGeneration !== gen) return;
      try {
        const evt = JSON.parse(e.data) as DockerEvent;
        this.handleDockerEvent(evt);
        channel?.postMessage({ type: "docker.event", payload: evt } satisfies SSEBroadcastMessage);
      } catch {
        // ignore
      }
    });

    es.addEventListener("self.reloading", (e: MessageEvent) => {
      if (this.sseGeneration !== gen) return;
      let bootId: string | undefined;
      try {
        const payload = JSON.parse(e.data) as { bootId?: string };
        bootId = payload.bootId;
      } catch {
        // ignore parse error
      }
      if (envId === "local") {
        this.beginSelfReload(bootId, true);
      } else {
        this.beginRemoteReload(envId, bootId, true);
      }
    });

    es.onerror = () => {
      if (this.sseGeneration !== gen) return;
      this.sseConnected = false;
      channel?.postMessage({ type: "status", connected: false } satisfies SSEBroadcastMessage);
    };
  }

  connectSSE(targetEnvId = this.activeConcreteEnvId) {
    this.disconnectSSE();
    const gen = ++this.sseGeneration;
    const envId = targetEnvId || "local";
    this.sseEnvId = envId;

    const canShare =
      typeof BroadcastChannel !== "undefined" &&
      typeof navigator !== "undefined" &&
      "locks" in navigator &&
      Boolean(navigator.locks);

    if (canShare) {
      const ch = new BroadcastChannel(`docking_sse_${envId}`);
      this.sseChannel = ch;

      ch.onmessage = (ev: MessageEvent<SSEBroadcastMessage>) => {
        if (this.sseGeneration !== gen) return;
        const msg = ev.data;
        if (!msg) return;
        if (msg.type === "ping") {
          if (this.eventSource) {
            ch.postMessage({
              type: "status",
              connected: this.sseConnected,
            } satisfies SSEBroadcastMessage);
            if (this.rawStatsHistory.length > 0) {
              ch.postMessage({
                type: "stats.history",
                payload: this.rawStatsHistory,
              } satisfies SSEBroadcastMessage);
            }
          }
        } else if (msg.type === "status") {
          this.sseConnected = msg.connected;
        } else if (msg.type === "stats.history") {
          this.sseConnected = true;
          this.recordStatsHistory(msg.payload);
        } else if (msg.type === "stats") {
          this.sseConnected = true;
          this.recordStatsSample(msg.payload);
        } else if (msg.type === "docker.event") {
          this.handleDockerEvent(msg.payload);
        } else if (msg.type === "self.reloading") {
          if (envId === "local") {
            this.beginSelfReload(msg.bootId, false);
          } else {
            this.beginRemoteReload(msg.envId || envId, msg.bootId, false);
          }
        }
      };

      ch.postMessage({ type: "ping" } satisfies SSEBroadcastMessage);

      void navigator.locks.request(`docking_sse_leader_${envId}`, () => {
        if (this.sseGeneration !== gen) return;
        this.openDirectEventSource(envId, ch, gen);
        return new Promise<void>((resolve) => {
          this.sseLockRelease = resolve;
        });
      });
      return;
    }

    if (typeof document === "undefined" || !document.hidden) {
      this.openDirectEventSource(envId, null, gen);
    }
    if (typeof document !== "undefined") {
      const onVis = () => {
        if (this.sseGeneration !== gen) return;
        if (document.hidden) {
          this.eventSource?.close();
          this.eventSource = null;
          this.sseConnected = false;
        } else if (!this.eventSource) {
          this.openDirectEventSource(envId, null, gen);
          void this.refreshSingleHost(envId);
        }
      };
      this.visibilityHandler = onVis;
      document.addEventListener("visibilitychange", onVis);
    }
  }

  disconnectSSE() {
    this.sseGeneration++;
    this.sseEnvId = "";
    if (this.visibilityHandler && typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", this.visibilityHandler);
      this.visibilityHandler = null;
    }
    if (this.eventSource) {
      this.eventSource.close();
      this.eventSource = null;
    }
    if (this.sseLockRelease) {
      const release = this.sseLockRelease;
      this.sseLockRelease = null;
      release();
    }
    if (this.sseChannel) {
      this.sseChannel.close();
      this.sseChannel = null;
    }
    this.sseConnected = false;
  }
}

export const appStore = new AppStore();
