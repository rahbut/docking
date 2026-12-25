export interface User {
  id: number;
  username: string;
  role: string;
  active: boolean;
  createdAt: string;
}

export interface AuthStatus {
  agentMode?: boolean;
  needsSetup: boolean;
  authenticated: boolean;
  hasPasskeys?: boolean;
  user: User | null;
}

export interface StacksMountIssue {
  containerPath: string;
  hostPath?: string;
  unmounted?: boolean;
  message: string;
}

export interface EnvironmentStatus {
  id: string;
  name: string;
  kind: "local" | "remote";
  endpoint: string;
  stacksDir: string;
  hasToken: boolean;
  publicHost: string;
  effectivePublicHost: string;
  tlsSkipVerify: boolean;
  isDefault: boolean;
  createdAt: string;
  connected: boolean;
  hostName?: string;
  dockerVersion?: string;
  dockingVersion?: string;
  latencyMs?: number;
  error?: string;
  stacksMountIssue?: StacksMountIssue;
}

export interface EnvironmentProbeResult {
  connected: boolean;
  hostName?: string;
  dockerVersion?: string;
  dockingVersion?: string;
  stacksDir?: string;
  latencyMs: number;
  error?: string;
  stacksMountIssue?: StacksMountIssue;
}

export interface FleetTotals {
  hostsTotal: number;
  hostsOnline: number;
  stacksTotal: number;
  stacksRunning: number;
  stacksExited: number;
  containersTotal: number;
  containersRunning: number;
  containersStopped: number;
  containersUnhealthy: number;
  updatesAvailable: number;
  staleStacks: number;
}

export interface FleetHostOverview {
  environment: EnvironmentStatus;
  overview?: OverviewData | null;
  stacks: Stack[];
  containers: ContainerSummary[];
  statsHistory?: Record<string, ContainerStats>[];
}

export interface FleetOverviewResponse {
  totals: FleetTotals;
  hosts: FleetHostOverview[];
}

export interface EnvSnapshotResponse {
  overview: OverviewData;
  stacks: Stack[];
  containers: ContainerSummary[];
  statsHistory?: Record<string, ContainerStats>[];
}

export interface APITokenRecord {
  id: string;
  userId: number;
  name: string;
  tokenPrefix: string;
  expiresAt?: string;
  lastUsedAt?: string;
  createdAt: string;
}

export interface PasskeyRecord {
  id: string;
  userId: number;
  name: string;
  lastUsedAt?: string;
  createdAt: string;
}

export interface HostInfo {
  environmentId: string;
  name: string;
  dockerVersion: string;
  operatingSystem: string;
  kernelVersion: string;
  architecture: string;
  cpus: number;
  memoryBytes: number;
  diskTotalBytes?: number;
  diskUsedBytes?: number;
  diskUsedPct?: number;
  diskPath?: string;
  containersTotal: number;
  containersRunning: number;
  containersPaused: number;
  containersStopped: number;
  imagesTotal: number;
  connected: boolean;
  error?: string;
  stacksMountIssue?: StacksMountIssue;
}

export interface BuildInfo {
  version: string;
  buildTime: string;
  bootId?: string;
  isContainer?: boolean;
  selfStackName?: string;
}

export interface HealthStatus {
  status: string;
  agentMode?: boolean;
  version?: string;
  buildTime?: string;
  bootId?: string;
  time?: string;
}

export interface SelfUpdateMetadata {
  selfUpdate: boolean;
  stackName?: string;
  bootId?: string;
}

export interface OverviewData {
  host: HostInfo;
  build?: BuildInfo;
  counts: {
    stacksTotal: number;
    stacksRunning: number;
    stacksExited: number;
    containersTotal: number;
    containersRunning: number;
    containersStopped: number;
    containersUnhealthy: number;
    updatesAvailable: number;
  };
}

export interface ServiceStatus {
  name: string;
  state: string;
  health?: string;
  image?: string;
  ports: string[];
  running: boolean;
}

export interface ServiceUpdateResult {
  image: string;
  localDigest?: string;
  remoteDigest?: string;
  updateAvailable: boolean;
  error?: string;
}

export interface Stack {
  name: string;
  status: string;
  isManaged: boolean;
  inStacksDir?: boolean;
  composeFileName: string;
  configFilePath?: string;
  composeYaml?: string;
  composeEnv?: string;
  services?: Record<string, ServiceStatus>;
  updateAvailable: boolean | null;
  updateDetails?: Record<string, ServiceUpdateResult>;
}

export interface PortMapping {
  ip?: string;
  privatePort: number;
  publicPort?: number;
  type: string;
}

export interface ContainerSummary {
  id: string;
  shortId: string;
  name: string;
  image: string;
  imageId: string;
  state: string;
  status: string;
  health?: string;
  created: string;
  ports: PortMapping[];
  stack?: string;
  service?: string;
  labels?: Record<string, string>;
  cpuPct?: number;
  memUsage?: number;
  memLimit?: number;
  memPct?: number;
}

export interface ContainerDetail {
  summary: ContainerSummary;
  raw: Record<string, unknown>;
}

export interface ContainerStats {
  containerId: string;
  cpuPct: number;
  memUsage: number;
  memLimit: number;
  memPct: number;
  netRxBytes: number;
  netTxBytes: number;
  netBytesPerSec?: number;
  blockReadBytes?: number;
  blockWriteBytes?: number;
  diskBytesPerSec?: number;
  timestamp: string;
}

export interface DockerEvent {
  type: string;
  action: string;
  actorId: string;
  actorName?: string;
  stack?: string;
  time: string;
}

export interface OperationSnapshot {
  id: string;
  environmentId: string;
  target: string;
  action: string;
  status: "running" | "succeeded" | "failed" | "blocked";
  error?: string;
  metadata?: unknown;
  startedAt: string;
  finishedAt?: string;
}

export interface ScannerStatus {
  engine: "grype" | "trivy";
  mode: "auto" | "docker" | "cli";
  image: string;
  approxMb: number;
  ready: boolean;
  via: "cli" | "docker" | "not_pulled";
}

export interface SecurityPolicy {
  scannerEngine: "grype" | "trivy";
  scannerMode: "auto" | "docker" | "cli";
  safePullEnabled: boolean;
  blockRegressionsOnly: boolean;
  maxCritical: number;
  maxHigh: number;
}

export interface CVEFinding {
  id: string;
  severity: string;
  packageName: string;
  installedVersion: string;
  fixedVersion?: string;
  title?: string;
  url?: string;
}

export interface CVEScanSummary {
  environmentId: string;
  imageDigest: string;
  imageRef: string;
  scanner: string;
  criticalCount: number;
  highCount: number;
  mediumCount: number;
  lowCount: number;
  fixableCritical: number;
  fixableHigh: number;
  scannedAt: string;
}

export interface ScanReport extends CVEScanSummary {
  findings: CVEFinding[];
}

export interface StackServiceSecurity {
  service: string;
  image: string;
  digest?: string;
  report?: ScanReport;
}

export interface SafePullBlockedService {
  service: string;
  image: string;
  digest: string;
  reason: string;
  criticalCount: number;
  highCount: number;
}

export interface SafePullBlockedMetadata {
  stackName: string;
  policy: SecurityPolicy;
  services: SafePullBlockedService[];
}

export interface AuditLog {
  id: number;
  createdAt: string;
  actorUsername: string;
  ipAddress: string;
  environmentId: string;
  resourceType: string;
  resourceId: string;
  action: string;
  outcome: string;
}

export interface ImageSummary {
  id: string;
  shortId: string;
  repoTags: string[];
  digests?: string[];
  size: number;
  created: string;
  containers: string[];
  inUse: boolean;
  dangling: boolean;
}

export interface ImageLayer {
  id: string;
  created: string;
  createdBy: string;
  size: number;
  comment?: string;
}

export interface ImageDetail {
  summary: ImageSummary;
  layers: ImageLayer[];
  raw: Record<string, unknown>;
}

export interface VolumeSummary {
  name: string;
  driver: string;
  mountpoint: string;
  scope: string;
  createdAt?: string;
  labels?: Record<string, string>;
  containers: string[];
  inUse: boolean;
  anonymous?: boolean;
}

export interface VolumeDetail {
  summary: VolumeSummary;
  raw: Record<string, unknown>;
}

export interface NetworkContainer {
  id: string;
  name: string;
  ipv4Address?: string;
  ipv6Address?: string;
  macAddress?: string;
}

export interface NetworkSummary {
  id: string;
  shortId: string;
  name: string;
  driver: string;
  scope: string;
  internal: boolean;
  attachable: boolean;
  subnet?: string;
  gateway?: string;
  containers: NetworkContainer[];
  builtIn: boolean;
  created: string;
}

export interface NetworkDetail {
  summary: NetworkSummary;
  raw: Record<string, unknown>;
}

export interface PruneResult {
  deletedCount: number;
  spaceReclaimed: number;
}

export interface FileEntry {
  name: string;
  path: string;
  isDir: boolean;
  isLink: boolean;
  size: number;
  mode: string;
  modTime?: string;
}

export interface FileContent {
  path: string;
  content: string;
  size: number;
  isBinary: boolean;
  truncated: boolean;
}

export interface AppSettings {
  updateCheckEnabled: boolean;
  updateCheckTime: string;
  lastUpdateCheckAt?: string;
  stacksDir: string;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  if (!res.ok) {
    let msg = `Request failed (${res.status})`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore non-json error body
    }
    throw new Error(msg);
  }
  return res.json() as Promise<T>;
}

export const api = {
  // Health (no-store for post-self-update readiness polling)
  health: async (): Promise<HealthStatus> => {
    const res = await fetch("/health", { cache: "no-store", credentials: "same-origin" });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return (await res.json()) as HealthStatus;
  },

  // Auth
  authStatus: () => request<AuthStatus>("/api/v1/auth/status"),
  setup: (username: string, password: string) =>
    request<{ user: User }>("/api/v1/auth/setup", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string) =>
    request<{ user: User }>("/api/v1/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    }),
  logout: () => request<{ ok: boolean }>("/api/v1/auth/logout", { method: "POST" }),

  // Environments & Fleet
  listEnvironments: (probe = true) =>
    request<{ environments: EnvironmentStatus[] }>(
      `/api/v1/environments${probe ? "" : "?probe=false"}`,
    ),
  createEnvironment: (payload: {
    name: string;
    endpoint: string;
    apiToken: string;
    publicHost?: string;
    stacksDir?: string;
    tlsSkipVerify?: boolean;
  }) =>
    request<{ environment: EnvironmentStatus }>("/api/v1/environments", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateEnvironment: (
    id: string,
    payload: {
      name?: string;
      endpoint?: string;
      apiToken?: string;
      publicHost?: string;
      stacksDir?: string;
      tlsSkipVerify?: boolean;
    },
  ) =>
    request<{ environment: EnvironmentStatus }>(
      `/api/v1/environments/${encodeURIComponent(id)}`,
      {
        method: "PUT",
        body: JSON.stringify(payload),
      },
    ),
  deleteEnvironment: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/environments/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  testEnvironment: (id: string) =>
    request<EnvironmentProbeResult>(
      `/api/v1/environments/${encodeURIComponent(id)}/test`,
      { method: "POST" },
    ),
  testNewEnvironment: (payload: {
    id?: string;
    endpoint: string;
    apiToken?: string;
    tlsSkipVerify?: boolean;
  }) =>
    request<EnvironmentProbeResult>("/api/v1/environments/test", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  fleetOverview: () => request<FleetOverviewResponse>("/api/v1/fleet/overview"),
  envSnapshot: (envId = "local") =>
    request<EnvSnapshotResponse>(`/api/v1/environments/${encodeURIComponent(envId)}/snapshot`),
  fleetCheckAllUpdates: () =>
    request<{ checked: number; updatesFound: number; hostsChecked: number }>(
      "/api/v1/fleet/check-all-updates",
      { method: "POST" },
    ),

  // Overview & Audit & Settings
  overview: (envId = "local") =>
    request<OverviewData>(`/api/v1/environments/${envId}/overview`),
  auditLogs: (filter?: {
    q?: string;
    environmentId?: string;
    resourceType?: string;
    outcome?: string;
  }) => {
    const params = new URLSearchParams();
    if (filter?.q) params.set("q", filter.q);
    if (filter?.environmentId) params.set("environmentId", filter.environmentId);
    if (filter?.resourceType) params.set("resourceType", filter.resourceType);
    if (filter?.outcome) params.set("outcome", filter.outcome);
    const qs = params.toString();
    return request<{ logs: AuditLog[] }>(`/api/v1/audit${qs ? `?${qs}` : ""}`);
  },
  listTokens: () => request<{ tokens: APITokenRecord[] }>("/api/v1/auth/tokens"),
  createToken: (name: string, expiresInDays = 0) =>
    request<{ token: string; record: APITokenRecord }>("/api/v1/auth/tokens", {
      method: "POST",
      body: JSON.stringify({ name, expiresInDays }),
    }),
  deleteToken: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/auth/tokens/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  listPasskeys: () => request<{ passkeys: PasskeyRecord[] }>("/api/v1/auth/passkeys"),
  deletePasskey: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/auth/passkeys/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  getSettings: () => request<AppSettings>("/api/v1/settings"),
  updateSettings: (payload: { updateCheckEnabled?: boolean; updateCheckTime?: string }) =>
    request<AppSettings>("/api/v1/settings", {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  checkAllStackUpdates: (envId = "local") =>
    request<{ checked: number; updatesFound: number }>(
      `/api/v1/environments/${envId}/stacks/check-all-updates`,
      { method: "POST" },
    ),

  // Stacks
  listStacks: (envId = "local") =>
    request<{ stacks: Stack[] }>(`/api/v1/environments/${envId}/stacks`),
  getStack: (name: string, envId = "local") =>
    request<{ stack: Stack }>(`/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}`),
  createStack: (
    payload: { name: string; composeYaml: string; composeEnv: string; deploy: boolean },
    envId = "local",
  ) =>
    request<{ stack: Stack; operationId?: string }>(`/api/v1/environments/${envId}/stacks`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  saveStack: (
    name: string,
    payload: { composeYaml: string; composeEnv: string },
    envId = "local",
  ) =>
    request<{ stack: Stack }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}`,
      {
        method: "PUT",
        body: JSON.stringify(payload),
      },
    ),
  deleteStack: (name: string, envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}`,
      { method: "DELETE" },
    ),
  runStackAction: (
    name: string,
    action: "deploy" | "stop" | "restart" | "down" | "pull" | "update",
    envId = "local",
  ) =>
    request<{ operationId: string; operation: OperationSnapshot }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}/${action}`,
      { method: "POST" },
    ),
  checkStackUpdates: (name: string, envId = "local") =>
    request<{ updateAvailable: boolean; services: Record<string, ServiceUpdateResult> }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}/check-updates`,
      { method: "POST" },
    ),
  composerize: (command: string, envId = "local") =>
    request<{ composeYaml: string }>(`/api/v1/environments/${envId}/stacks/composerize`, {
      method: "POST",
      body: JSON.stringify({ command }),
    }),

  // Operations
  listOperations: (envId = "local") =>
    request<{ operations: OperationSnapshot[] }>(
      `/api/v1/environments/${encodeURIComponent(envId)}/operations`,
    ),
  getOperation: (id: string, envId = "local") =>
    request<{ operation: OperationSnapshot }>(
      `/api/v1/environments/${encodeURIComponent(envId)}/operations/${encodeURIComponent(id)}`,
    ),

  // Containers
  listContainers: (envId = "local") =>
    request<{ containers: ContainerSummary[] }>(`/api/v1/environments/${envId}/containers`),
  inspectContainer: (id: string, envId = "local") =>
    request<ContainerDetail>(`/api/v1/environments/${envId}/containers/${encodeURIComponent(id)}`),
  containerAction: (
    id: string,
    action: "start" | "stop" | "restart" | "pause" | "unpause",
    envId = "local",
  ) =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/containers/${encodeURIComponent(id)}/${action}`,
      { method: "POST" },
    ),
  removeContainer: (id: string, force = false, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/containers/${encodeURIComponent(id)}?force=${force}`,
      { method: "DELETE" },
    ),
  updateContainerResources: (
    id: string,
    payload: {
      cpus?: number;
      memoryBytes?: number;
      restartPolicy?: string;
      maxRetryCount?: number;
    },
    envId = "local",
  ) =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/containers/${encodeURIComponent(id)}/resources`,
      { method: "PATCH", body: JSON.stringify(payload) },
    ),

  // Images
  listImages: (envId = "local") =>
    request<{ images: ImageSummary[] }>(`/api/v1/environments/${envId}/images`),
  inspectImage: (id: string, envId = "local") =>
    request<ImageDetail>(`/api/v1/environments/${envId}/images/${encodeURIComponent(id)}`),
  pullImage: (image: string, envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot }>(
      `/api/v1/environments/${envId}/images/pull`,
      { method: "POST", body: JSON.stringify({ image }) },
    ),
  removeImage: (id: string, force = false, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/images/${encodeURIComponent(id)}?force=${force}`,
      { method: "DELETE" },
    ),
  pruneImages: (all = false, envId = "local") =>
    request<PruneResult>(`/api/v1/environments/${envId}/images/prune`, {
      method: "POST",
      body: JSON.stringify({ all }),
    }),

  // Volumes
  listVolumes: (envId = "local") =>
    request<{ volumes: VolumeSummary[] }>(`/api/v1/environments/${envId}/volumes`),
  inspectVolume: (name: string, envId = "local") =>
    request<VolumeDetail>(`/api/v1/environments/${envId}/volumes/${encodeURIComponent(name)}`),
  createVolume: (name: string, driver = "local", envId = "local") =>
    request<{ volume: VolumeSummary }>(`/api/v1/environments/${envId}/volumes`, {
      method: "POST",
      body: JSON.stringify({ name, driver }),
    }),
  removeVolume: (name: string, force = false, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/volumes/${encodeURIComponent(name)}?force=${force}`,
      { method: "DELETE" },
    ),
  pruneVolumes: (all = false, envId = "local") =>
    request<PruneResult>(`/api/v1/environments/${envId}/volumes/prune`, {
      method: "POST",
      body: JSON.stringify({ all }),
    }),

  // Networks
  listNetworks: (envId = "local") =>
    request<{ networks: NetworkSummary[] }>(`/api/v1/environments/${envId}/networks`),
  inspectNetwork: (id: string, envId = "local") =>
    request<NetworkDetail>(`/api/v1/environments/${envId}/networks/${encodeURIComponent(id)}`),
  createNetwork: (
    payload: {
      name: string;
      driver: string;
      subnet?: string;
      gateway?: string;
      internal?: boolean;
      attachable?: boolean;
    },
    envId = "local",
  ) =>
    request<{ network: NetworkSummary }>(`/api/v1/environments/${envId}/networks`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  removeNetwork: (id: string, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/networks/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    ),
  connectNetwork: (networkId: string, containerId: string, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/networks/${encodeURIComponent(networkId)}/connect`,
      { method: "POST", body: JSON.stringify({ containerId }) },
    ),
  disconnectNetwork: (networkId: string, containerId: string, force = false, envId = "local") =>
    request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/networks/${encodeURIComponent(networkId)}/disconnect`,
      { method: "POST", body: JSON.stringify({ containerId, force }) },
    ),
  pruneNetworks: (envId = "local") =>
    request<PruneResult>(`/api/v1/environments/${envId}/networks/prune`, { method: "POST" }),

  // Container & Volume Files
  listFiles: (kind: "container" | "volume", targetId: string, dirPath = "/", envId = "local") => {
    const base = kind === "container" ? "containers" : "volumes";
    return request<{ path: string; entries: FileEntry[] }>(
      `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(dirPath)}`,
    );
  },
  readFile: (kind: "container" | "volume", targetId: string, filePath: string, envId = "local") => {
    const base = kind === "container" ? "containers" : "volumes";
    return request<FileContent>(
      `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(filePath)}&action=read`,
    );
  },
  writeFile: (
    kind: "container" | "volume",
    targetId: string,
    filePath: string,
    content: string,
    envId = "local",
  ) => {
    const base = kind === "container" ? "containers" : "volumes";
    return request<{ ok: boolean; path: string; size: number }>(
      `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(filePath)}`,
      { method: "PUT", body: JSON.stringify({ content }) },
    );
  },
  uploadFile: async (
    kind: "container" | "volume",
    targetId: string,
    dirPath: string,
    file: File,
    envId = "local",
  ) => {
    const base = kind === "container" ? "containers" : "volumes";
    const fd = new FormData();
    fd.append("file", file);
    const res = await fetch(
      `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(dirPath)}`,
      { method: "PUT", credentials: "same-origin", body: fd },
    );
    if (!res.ok) {
      let msg = `Upload failed (${res.status})`;
      try {
        const d = await res.json();
        if (d?.error) msg = d.error;
      } catch {
        // ignore
      }
      throw new Error(msg);
    }
    return res.json() as Promise<{ ok: boolean; path: string; size: number }>;
  },
  deleteFile: (kind: "container" | "volume", targetId: string, filePath: string, envId = "local") => {
    const base = kind === "container" ? "containers" : "volumes";
    return request<{ ok: boolean }>(
      `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(filePath)}`,
      { method: "DELETE" },
    );
  },
  fileDownloadUrl: (kind: "container" | "volume", targetId: string, filePath: string, envId = "local") => {
    const base = kind === "container" ? "containers" : "volumes";
    return `/api/v1/environments/${envId}/${base}/${encodeURIComponent(targetId)}/files?path=${encodeURIComponent(filePath)}&action=download`;
  },

  // Security, CVE Scanning & Safe-Pull
  securityStatus: (envId = "local") =>
    request<{ scanner: ScannerStatus; policy: SecurityPolicy }>(
      `/api/v1/environments/${envId}/security/status`,
    ),
  updateSecurityPolicy: (
    payload: Partial<SecurityPolicy>,
    envId = "local",
  ) =>
    request<{ policy: SecurityPolicy; scanner: ScannerStatus }>(
      `/api/v1/environments/${envId}/security/policy`,
      { method: "PUT", body: JSON.stringify(payload) },
    ),
  pullScannerImage: (engine?: "grype" | "trivy", envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot }>(
      `/api/v1/environments/${envId}/security/scanner/pull`,
      { method: "POST", body: JSON.stringify(engine ? { engine } : {}) },
    ),
  listCVEScans: (envId = "local") =>
    request<{
      scans: CVEScanSummary[];
      activeScan?: OperationSnapshot | null;
      totals: {
        scannedImages: number;
        critical: number;
        fixableCritical: number;
        high: number;
        medium: number;
        low: number;
      };
    }>(`/api/v1/environments/${envId}/security/scans`),
  getCVEScan: (digest: string, envId = "local") =>
    request<ScanReport>(
      `/api/v1/environments/${envId}/security/scans/${encodeURIComponent(digest)}`,
    ),
  cveExportUrl: (digest: string, format: "json" | "csv" | "sarif", envId = "local") =>
    `/api/v1/environments/${envId}/security/scans/${encodeURIComponent(digest)}/export?format=${format}`,
  scanImage: (imageId: string, envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot; alreadyRunning?: boolean }>(
      `/api/v1/environments/${envId}/images/${encodeURIComponent(imageId)}/scan`,
      { method: "POST" },
    ),
  scanAllImages: (envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot; alreadyRunning?: boolean }>(
      `/api/v1/environments/${envId}/security/scan-all`,
      { method: "POST" },
    ),
  getStackSecurity: (name: string, envId = "local") =>
    request<{ stack: string; services: StackServiceSecurity[]; policy: SecurityPolicy }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}/security`,
    ),
  scanStack: (name: string, envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot; alreadyRunning?: boolean }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}/scan`,
      { method: "POST" },
    ),
  safeUpdateStack: (name: string, envId = "local") =>
    request<{ operationId: string; operation: OperationSnapshot }>(
      `/api/v1/environments/${envId}/stacks/${encodeURIComponent(name)}/safe-update`,
      { method: "POST" },
    ),
};

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, i);
  return `${val >= 100 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
}

export function formatRate(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return "0 B/s";
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatImageRef(ref: string): string {
  if (!ref) return "";
  if (ref.startsWith("sha256:") && ref.length > 19) {
    return ref.slice(0, 19);
  }
  return ref;
}
