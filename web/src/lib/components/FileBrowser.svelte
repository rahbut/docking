<script lang="ts">
  import {
    Folder,
    FileText,
    Download,
    Upload,
    Trash2,
    Save,
    RefreshCw,
    ChevronRight,
    FilePlus,
    X,
    CornerLeftUp,
  } from "lucide-svelte";
  import { api, formatBytes, type FileContent, type FileEntry } from "../api/client";
  import { appStore } from "../stores/app.svelte";
  import CodeEditor from "./CodeEditor.svelte";

  interface Props {
    kind: "container" | "volume";
    targetId: string;
    envId?: string;
  }

  let { kind, targetId, envId = "local" }: Props = $props();

  let currentPath = $state("/");
  let pathInput = $state("/");
  let entries = $state<FileEntry[]>([]);
  let loading = $state(false);
  let errorMsg = $state("");
  let notice = $state("");

  // Active open file in editor
  let openFile = $state<FileContent | null>(null);
  let editorText = $state("");
  let dirty = $state(false);
  let saving = $state(false);
  let uploading = $state(false);

  // New file inline prompt
  let newFileOpen = $state(false);
  let newFileName = $state("");

  let fileInputEl: HTMLInputElement | null = $state(null);

  const breadcrumbs = $derived.by(() => {
    const parts = currentPath.split("/").filter(Boolean);
    const crumbs: { label: string; path: string }[] = [{ label: "/", path: "/" }];
    let acc = "";
    for (const part of parts) {
      acc += "/" + part;
      crumbs.push({ label: part, path: acc });
    }
    return crumbs;
  });

  async function browse(dir: string) {
    loading = true;
    errorMsg = "";
    notice = "";
    try {
      const res = await api.listFiles(kind, targetId, dir, envId);
      currentPath = res.path || "/";
      pathInput = currentPath;
      entries = res.entries ?? [];
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to list files";
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void kind;
    void targetId;
    openFile = null;
    void browse("/");
  });

  function goUp() {
    if (currentPath === "/") return;
    const parts = currentPath.split("/").filter(Boolean);
    parts.pop();
    void browse("/" + parts.join("/"));
  }

  async function handleEntryClick(entry: FileEntry) {
    if (entry.isDir) {
      openFile = null;
      await browse(entry.path);
      return;
    }
    errorMsg = "";
    notice = "";
    try {
      const fc = await api.readFile(kind, targetId, entry.path, envId);
      openFile = fc;
      editorText = fc.content;
      dirty = false;
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to read file";
    }
  }

  async function handleSave() {
    if (!openFile) return;
    saving = true;
    errorMsg = "";
    notice = "";
    try {
      await api.writeFile(kind, targetId, openFile.path, editorText, envId);
      dirty = false;
      notice = `Saved ${openFile.path}`;
      await browse(currentPath);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to save file";
    } finally {
      saving = false;
    }
  }

  async function handleCreateFile(e: SubmitEvent) {
    e.preventDefault();
    const clean = newFileName.trim().replace(/^\/+/, "");
    if (!clean) return;
    const fullPath = currentPath === "/" ? `/${clean}` : `${currentPath}/${clean}`;
    errorMsg = "";
    try {
      await api.writeFile(kind, targetId, fullPath, "", envId);
      newFileOpen = false;
      newFileName = "";
      await browse(currentPath);
      const fc = await api.readFile(kind, targetId, fullPath, envId);
      openFile = fc;
      editorText = fc.content;
      dirty = false;
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Failed to create file";
    }
  }

  async function handleUploadChange(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploading = true;
    errorMsg = "";
    notice = "";
    try {
      const res = await api.uploadFile(kind, targetId, currentPath, file, envId);
      notice = `Uploaded ${res.path} (${formatBytes(res.size)})`;
      await browse(currentPath);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Upload failed";
    } finally {
      uploading = false;
      input.value = "";
    }
  }

  async function handleDelete(e: MouseEvent, entry: FileEntry) {
    e.stopPropagation();
    const ok = await appStore.confirm({
      title: entry.isDir ? "Delete directory" : "Delete file",
      message: `Permanently delete "${entry.path}"? This cannot be undone.`,
      confirmLabel: "Delete",
      tone: "danger",
    });
    if (!ok) return;
    errorMsg = "";
    try {
      await api.deleteFile(kind, targetId, entry.path, envId);
      if (openFile?.path === entry.path) openFile = null;
      await browse(currentPath);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "Delete failed";
    }
  }

  function handlePathSubmit(e: SubmitEvent) {
    e.preventDefault();
    void browse(pathInput.trim() || "/");
  }

  function editorLang(p: string): "yaml" | "env" {
    const lower = p.toLowerCase();
    if (lower.endsWith(".yml") || lower.endsWith(".yaml")) return "yaml";
    return "env";
  }
</script>

<div class="flex flex-col gap-4">
  <!-- Breadcrumbs & Actions -->
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="flex flex-wrap items-center gap-1 text-[13.5px] font-mono">
      {#each breadcrumbs as crumb, idx (crumb.path)}
        {#if idx > 0}
          <ChevronRight class="h-3.5 w-3.5 text-slate-400" />
        {/if}
        <button
          class="rounded-md px-2 py-0.5 hover:bg-slate-100 dark:hover:bg-[#161b22] text-slate-700 dark:text-[#f0f6fc] cursor-pointer"
          onclick={() => browse(crumb.path)}
        >
          {crumb.label}
        </button>
      {/each}
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <form class="flex items-center gap-1.5" onsubmit={handlePathSubmit}>
        <input
          bind:value={pathInput}
          placeholder="/path/to/dir"
          class="input-field py-1! px-2.5! w-48! font-mono text-[12.5px]!"
        />
      </form>

      <button
        class="btn btn-normal btn-sm"
        onclick={() => (newFileOpen = !newFileOpen)}
      >
        <FilePlus class="h-3.5 w-3.5" />
        New File
      </button>

      <input
        bind:this={fileInputEl}
        type="file"
        class="hidden"
        onchange={handleUploadChange}
      />
      <button
        class="btn btn-normal btn-sm"
        disabled={uploading}
        onclick={() => fileInputEl?.click()}
      >
        <Upload class="h-3.5 w-3.5" />
        {uploading ? "Uploading..." : "Upload"}
      </button>

      <button
        class="btn btn-normal btn-sm px-2!"
        title="Refresh directory"
        onclick={() => browse(currentPath)}
      >
        <RefreshCw class="h-3.5 w-3.5 {loading ? 'animate-spin' : ''}" />
      </button>
    </div>
  </div>

  {#if newFileOpen}
    <form class="inset-surface p-3 flex items-center gap-2" onsubmit={handleCreateFile}>
      <span class="font-mono text-[13px] text-slate-500">{currentPath === "/" ? "/" : `${currentPath}/`}</span>
      <input
        bind:value={newFileName}
        placeholder="filename.conf"
        class="input-field py-1! flex-1 max-w-xs font-mono text-[13px]!"
        required
      />
      <button type="submit" class="btn btn-primary btn-sm">Create</button>
      <button type="button" class="btn btn-normal btn-sm" onclick={() => (newFileOpen = false)}>
        Cancel
      </button>
    </form>
  {/if}

  {#if notice}
    <div class="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3.5 py-2 text-[13.5px] text-emerald-300">
      {notice}
    </div>
  {/if}
  {#if errorMsg}
    <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2 text-[13.5px] text-rose-400">
      {errorMsg}
    </div>
  {/if}

  <div class="grid grid-cols-1 gap-5 {openFile ? 'xl:grid-cols-12' : ''}">
    <!-- Directory Listing -->
    <div class="inset-surface p-2 {openFile ? 'xl:col-span-5' : ''} max-h-[520px] overflow-y-auto">
      {#if loading && entries.length === 0}
        <div class="py-10 text-center text-[14px] text-slate-500">Loading files...</div>
      {:else}
        <div class="flex flex-col divide-y divide-slate-100 dark:divide-[#1d2634]/50">
          {#if currentPath !== "/"}
            <button
              class="calm-row flex items-center gap-2.5 px-3 py-2 text-left text-[13.5px] text-slate-500 hover:text-slate-900 dark:hover:text-[#f0f6fc]"
              onclick={goUp}
            >
              <CornerLeftUp class="h-4 w-4" />
              <span class="font-mono">..</span>
            </button>
          {/if}

          {#if entries.length === 0 && !loading}
            <div class="py-10 text-center text-[14px] text-slate-500 dark:text-[#575c62]">
              Empty directory
            </div>
          {:else}
            {#each entries as entry (entry.path)}
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <div
                class="calm-row min-h-[44px]! flex items-center justify-between gap-3 px-3 py-1.5 cursor-pointer {openFile?.path === entry.path ? 'bg-[#74c2ff]/10' : ''}"
                onclick={() => handleEntryClick(entry)}
              >
                <div class="flex items-center gap-2.5 min-w-0">
                  {#if entry.isDir}
                    <Folder class="h-4 w-4 text-[#74c2ff] shrink-0" />
                  {:else}
                    <FileText class="h-4 w-4 text-slate-400 shrink-0" />
                  {/if}
                  <span class="truncate font-mono text-[13.5px] text-slate-800 dark:text-[#f0f6fc]">
                    {entry.name}
                  </span>
                </div>

                <div class="flex items-center gap-3 shrink-0">
                  <span class="hidden sm:inline font-mono text-[12px] text-slate-400 dark:text-[#575c62]">
                    {entry.mode}
                  </span>
                  <span class="font-mono text-[12.5px] text-slate-500 dark:text-[#b1b8c0] w-16 text-right">
                    {entry.isDir ? "dir" : formatBytes(entry.size)}
                  </span>

                  <div class="flex items-center gap-1">
                    {#if !entry.isDir}
                      <a
                        href={api.fileDownloadUrl(kind, targetId, entry.path, envId)}
                        onclick={(e) => e.stopPropagation()}
                        class="rounded-md p-1.5 text-slate-400 hover:bg-slate-200 dark:hover:bg-[#161b22] hover:text-[#74c2ff]"
                        title="Download file"
                      >
                        <Download class="h-3.5 w-3.5" />
                      </a>
                    {/if}
                    <button
                      class="rounded-md p-1.5 text-slate-400 hover:bg-slate-200 dark:hover:bg-[#161b22] hover:text-rose-400 cursor-pointer"
                      title="Delete"
                      onclick={(e) => handleDelete(e, entry)}
                    >
                      <Trash2 class="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              </div>
            {/each}
          {/if}
        </div>
      {/if}
    </div>

    <!-- Inline CodeMirror File Viewer / Editor -->
    {#if openFile}
      <div class="xl:col-span-7 flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="truncate font-mono text-[14px] font-semibold text-slate-900 dark:text-[#f0f6fc]">
              {openFile.path}
            </div>
            <div class="text-[12.5px] text-slate-500 dark:text-[#575c62]">
              {formatBytes(openFile.size)}
              {#if openFile.truncated}
                · truncated preview (read-only)
              {/if}
            </div>
          </div>

          <div class="flex items-center gap-2">
            <a
              href={api.fileDownloadUrl(kind, targetId, openFile.path, envId)}
              class="btn btn-normal btn-sm"
            >
              <Download class="h-3.5 w-3.5" />
              Download
            </a>
            {#if !openFile.isBinary && !openFile.truncated}
              <button
                class="btn btn-primary btn-sm"
                disabled={!dirty || saving}
                onclick={handleSave}
              >
                <Save class="h-3.5 w-3.5" />
                {saving ? "Saving..." : dirty ? "Save" : "Saved"}
              </button>
            {/if}
            <button
              class="btn btn-normal btn-sm px-2!"
              title="Close file"
              onclick={() => (openFile = null)}
            >
              <X class="h-4 w-4" />
            </button>
          </div>
        </div>

        {#if openFile.isBinary}
          <div class="inset-surface py-14 text-center">
            <p class="text-[14.5px] text-slate-500 dark:text-[#b1b8c0]">
              Binary file ({formatBytes(openFile.size)}) cannot be edited inline.
            </p>
            <a
              href={api.fileDownloadUrl(kind, targetId, openFile.path, envId)}
              class="btn btn-primary btn-sm mt-3"
            >
              <Download class="h-3.5 w-3.5" />
              Download File
            </a>
          </div>
        {:else}
          <CodeEditor
            bind:value={editorText}
            language={editorLang(openFile.path)}
            readonly={openFile.truncated}
            minHeight="440px"
            onchange={() => (dirty = true)}
          />
        {/if}
      </div>
    {/if}
  </div>
</div>
