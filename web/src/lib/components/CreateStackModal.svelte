<script lang="ts">
  import { X, Wand2, ArrowRight } from "lucide-svelte";
  import { api } from "../api/client";
  import { appStore } from "../stores/app.svelte";
  import CodeEditor from "./CodeEditor.svelte";

  let newName = $state("");
  let targetEnvId = $state("local");
  let newYaml = $state(
    `services:\n  app:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n      - "8080:80"\n`,
  );
  let newEnv = $state("");
  let deployImmediately = $state(true);
  let createError = $state("");
  let creating = $state(false);

  // Integrated docker run -> Compose converter
  let showConverter = $state(false);
  let dockerRunCmd = $state("");
  let convertError = $state("");
  let converting = $state(false);

  $effect(() => {
    if (appStore.createStackOpen) {
      targetEnvId = appStore.isAllHosts ? "local" : appStore.envId;
    }
  });

  const targetStacksDir = $derived(
    appStore.environments.find((e) => e.id === targetEnvId)?.stacksDir || "/opt/stacks",
  );

  async function convertDockerRun() {
    convertError = "";
    if (!dockerRunCmd.trim()) return;
    converting = true;
    try {
      const res = await api.composerize(dockerRunCmd, targetEnvId);
      newYaml = res.composeYaml;
      // Auto-suggest stack name from --name if user hasn't typed one yet
      if (!newName.trim()) {
        const match = dockerRunCmd.match(/--name(?:=|\s+)([a-zA-Z0-9_-]+)/);
        if (match?.[1]) {
          newName = match[1].toLowerCase();
        }
      }
      showConverter = false;
    } catch (err) {
      convertError = err instanceof Error ? err.message : "Conversion failed";
    } finally {
      converting = false;
    }
  }

  async function handleCreate(e: SubmitEvent) {
    e.preventDefault();
    createError = "";
    creating = true;
    try {
      const res = await api.createStack(
        {
          name: newName.trim().toLowerCase(),
          composeYaml: newYaml,
          composeEnv: newEnv,
          deploy: deployImmediately,
        },
        targetEnvId,
      );
      appStore.createStackOpen = false;
      const createdName = res.stack.name;
      const destEnv = targetEnvId;
      newName = "";
      newEnv = "";
      dockerRunCmd = "";
      if (res.operationId) {
        appStore.setStackOperation(createdName, res.operationId, `deploy · ${createdName}`, destEnv);
      }
      await appStore.refreshAll();
      appStore.navigate({ page: "stack-detail", envId: destEnv, name: createdName });
    } catch (err) {
      createError = err instanceof Error ? err.message : "Failed to create stack";
    } finally {
      creating = false;
    }
  }
</script>

{#if appStore.createStackOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    onclick={() => (appStore.createStackOpen = false)}
  >
    <div
      class="shadow-box big-padding w-full max-w-3xl max-h-[90vh] overflow-y-auto"
      onclick={(e) => e.stopPropagation()}
    >
      <div class="flex items-center justify-between mb-5">
        <div class="flex items-center gap-3">
          <h2>New Compose Stack</h2>
          <button
            type="button"
            class="btn btn-normal btn-sm"
            onclick={() => (showConverter = !showConverter)}
          >
            <Wand2 class="h-3.5 w-3.5 text-[#74c2ff]" />
            {showConverter ? "Hide Converter" : "From docker run"}
          </button>
        </div>
        <button
          class="btn btn-normal btn-sm"
          onclick={() => (appStore.createStackOpen = false)}
        >
          <X class="h-4 w-4" />
        </button>
      </div>

      {#if showConverter}
        <div class="inset-surface p-4 mb-5 flex flex-col gap-3">
          <div class="text-[13.5px] font-medium text-slate-700 dark:text-[#f0f6fc]">
            Paste a <code class="font-mono">docker run</code> command to populate <code class="font-mono">compose.yaml</code>
          </div>
          <textarea
            bind:value={dockerRunCmd}
            rows="2"
            class="input-field font-mono text-[13px]"
            placeholder="docker run -d --name whoami -p 8080:80 traefik/whoami"
          ></textarea>
          <div class="flex items-center gap-3">
            <button
              type="button"
              class="btn btn-primary btn-sm"
              onclick={convertDockerRun}
              disabled={converting}
            >
              Convert into YAML
              <ArrowRight class="h-3.5 w-3.5" />
            </button>
            {#if convertError}
              <span class="text-[13px] text-rose-400">{convertError}</span>
            {/if}
          </div>
        </div>
      {/if}

      <form class="flex flex-col gap-4" onsubmit={handleCreate}>
        {#if appStore.hasMultipleHosts}
          <div>
            <label class="block text-[14px] font-medium mb-1.5" for="new-stack-host">
              Target Host
            </label>
            <select id="new-stack-host" class="input-field" bind:value={targetEnvId}>
              {#each appStore.environments as env (env.id)}
                <option value={env.id} disabled={!env.connected}>
                  {appStore.envDisplayName(env.id)}{env.kind === "local" ? " (local)" : ""}{env.connected ? "" : " — offline"}
                </option>
              {/each}
            </select>
          </div>
        {/if}

        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="new-stack-name">
            Stack Name
          </label>
          <input
            id="new-stack-name"
            class="input-field font-mono"
            bind:value={newName}
            placeholder="my-stack"
            pattern="[a-z0-9_-]+"
            required
          />
          <p class="mt-1 text-[13px] text-slate-500 dark:text-[#575c62]">
            Saved to <span class="font-mono">{targetStacksDir}/{newName || "<name>"}/compose.yaml</span>
            {#if appStore.hasMultipleHosts}
              on <span class="font-medium text-slate-700 dark:text-[#b1b8c0]">{appStore.envDisplayName(targetEnvId)}</span>
            {/if}
          </p>
        </div>

        <div>
          <div class="text-[14px] font-medium mb-1.5">compose.yaml</div>
          <CodeEditor bind:value={newYaml} language="yaml" minHeight="240px" />
        </div>

        <div>
          <div class="text-[14px] font-medium mb-1.5">.env (optional)</div>
          <CodeEditor bind:value={newEnv} language="env" minHeight="90px" />
        </div>

        <label class="flex items-center gap-2.5 text-[14px] cursor-pointer">
          <input type="checkbox" bind:checked={deployImmediately} class="h-4 w-4" />
          Deploy immediately after saving
        </label>

        {#if createError}
          <div class="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-[13.5px] text-rose-400">
            {createError}
          </div>
        {/if}

        <div class="flex justify-end gap-2.5 mt-2">
          <button
            type="button"
            class="btn btn-normal"
            onclick={() => (appStore.createStackOpen = false)}
          >
            Cancel
          </button>
          <button type="submit" class="btn btn-primary" disabled={creating}>
            {creating ? "Creating..." : "Create Stack"}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}
