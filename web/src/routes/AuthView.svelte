<script lang="ts">
  import { Fingerprint } from "lucide-svelte";
  import { api } from "../lib/api/client";
  import { isPasskeySupported, loginWithPasskey } from "../lib/api/webauthn";
  import { appStore } from "../lib/stores/app.svelte";

  let username = $state("admin");
  let password = $state("");
  let confirmPassword = $state("");
  let error = $state("");
  let submitting = $state(false);
  let passkeyLoading = $state(false);

  const canUsePasskey = $derived(
    !appStore.needsSetup && appStore.hasPasskeys && isPasskeySupported(),
  );

  async function handleSubmit(e: SubmitEvent) {
    e.preventDefault();
    error = "";

    if (appStore.needsSetup && password !== confirmPassword) {
      error = "Passwords do not match.";
      return;
    }

    submitting = true;
    try {
      const res = appStore.needsSetup
        ? await api.setup(username.trim(), password)
        : await api.login(username.trim(), password);
      await appStore.onAuthenticated(res.user);
    } catch (err) {
      error = err instanceof Error ? err.message : "Authentication failed";
    } finally {
      submitting = false;
    }
  }

  async function handlePasskeySignIn() {
    error = "";
    passkeyLoading = true;
    try {
      const user = await loginWithPasskey();
      await appStore.onAuthenticated(user);
    } catch (err) {
      error = err instanceof Error ? err.message : "Passkey sign-in failed";
    } finally {
      passkeyLoading = false;
    }
  }
</script>

<div class="flex min-h-screen items-center justify-center px-4 py-12">
  <div class="shadow-box big-padding w-full max-w-md">
    <div class="flex flex-col items-center text-center mb-7">
      <img
        src="/favicon-192x192.png"
        alt="Docking"
        class="mb-3 h-16 w-16 object-contain drop-shadow-md"
      />
      <h1 class="text-[28px]!">Docking</h1>
      <p class="mt-1 text-[14.5px] text-slate-500 dark:text-[#575c62]">
        {appStore.needsSetup
          ? "Create your initial administrator account"
          : "Sign in to your Docker workbench"}
      </p>
    </div>

    <form class="flex flex-col gap-4" onsubmit={handleSubmit}>
      <div>
        <label class="block text-[14px] font-medium mb-1.5" for="username">
          Username
        </label>
        <input
          id="username"
          class="input-field"
          bind:value={username}
          autocomplete="username"
          required
        />
      </div>

      <div>
        <label class="block text-[14px] font-medium mb-1.5" for="password">
          Password
        </label>
        <input
          id="password"
          type="password"
          class="input-field"
          bind:value={password}
          autocomplete={appStore.needsSetup ? "new-password" : "current-password"}
          minlength={appStore.needsSetup ? 8 : 1}
          required
        />
      </div>

      {#if appStore.needsSetup}
        <div>
          <label class="block text-[14px] font-medium mb-1.5" for="confirm">
            Confirm Password
          </label>
          <input
            id="confirm"
            type="password"
            class="input-field"
            bind:value={confirmPassword}
            autocomplete="new-password"
            minlength="8"
            required
          />
        </div>
      {/if}

      {#if error}
        <div
          class="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2.5 text-[13.5px] text-rose-400"
        >
          {error}
        </div>
      {/if}

      <button class="btn btn-primary mt-2 h-11 text-[15px]" type="submit" disabled={submitting || passkeyLoading}>
        {submitting
          ? "Please wait..."
          : appStore.needsSetup
            ? "Create Admin Account"
            : "Sign In"}
      </button>

      {#if canUsePasskey}
        <div class="relative my-1 flex items-center justify-center">
          <div class="w-full border-t border-slate-200 dark:border-[#1d2634]"></div>
          <span class="bg-white dark:bg-[#0d1117] px-3 text-[12.5px] text-slate-400">or</span>
          <div class="w-full border-t border-slate-200 dark:border-[#1d2634]"></div>
        </div>

        <button
          type="button"
          class="btn btn-normal h-11 text-[14.5px]"
          disabled={submitting || passkeyLoading}
          onclick={handlePasskeySignIn}
        >
          <Fingerprint class="h-4 w-4 text-[#74c2ff]" />
          {passkeyLoading ? "Waiting for passkey..." : "Sign in with Passkey"}
        </button>
      {/if}
    </form>
  </div>
</div>
