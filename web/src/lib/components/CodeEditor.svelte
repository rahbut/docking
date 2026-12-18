<script lang="ts">
  import { onDestroy, onMount, untrack } from "svelte";
  import { EditorView, basicSetup } from "codemirror";
  import { Compartment, EditorState } from "@codemirror/state";
  import { yaml } from "@codemirror/lang-yaml";
  import { oneDark } from "@codemirror/theme-one-dark";
  import { appStore } from "../stores/app.svelte";

  interface Props {
    value: string;
    language?: "yaml" | "env";
    readonly?: boolean;
    minHeight?: string;
    onchange?: (val: string) => void;
  }

  let {
    value = $bindable(""),
    language = "yaml",
    readonly = false,
    minHeight = "380px",
    onchange,
  }: Props = $props();

  let hostEl: HTMLDivElement;
  let view: EditorView | null = null;
  let updatingFromEditor = false;

  const languageComp = new Compartment();
  const themeComp = new Compartment();
  const readOnlyComp = new Compartment();

  function languageExtension(lang: "yaml" | "env") {
    return lang === "yaml" ? yaml() : [];
  }

  function themeExtension(theme: "dark" | "light") {
    return theme === "dark" ? oneDark : [];
  }

  onMount(() => {
    const initialDoc = untrack(() => value);
    const initialLang = untrack(() => language);
    const initialTheme = untrack(() => appStore.theme);
    const initialReadOnly = untrack(() => readonly);

    view = new EditorView({
      state: EditorState.create({
        doc: initialDoc,
        extensions: [
          basicSetup,
          EditorView.lineWrapping,
          readOnlyComp.of(EditorState.readOnly.of(initialReadOnly)),
          languageComp.of(languageExtension(initialLang)),
          themeComp.of(themeExtension(initialTheme)),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) {
              updatingFromEditor = true;
              const next = update.state.doc.toString();
              value = next;
              onchange?.(next);
              updatingFromEditor = false;
            }
          }),
        ],
      }),
      parent: hostEl,
    });
  });

  // Reconfigure theme in place without recreating the editor
  $effect(() => {
    const theme = appStore.theme;
    if (view) {
      view.dispatch({
        effects: themeComp.reconfigure(themeExtension(theme)),
      });
    }
  });

  // Reconfigure readonly in place without recreating the editor
  $effect(() => {
    const ro = readonly;
    if (view) {
      view.dispatch({
        effects: readOnlyComp.reconfigure(EditorState.readOnly.of(ro)),
      });
    }
  });

  // Reconfigure language in place without recreating the editor
  $effect(() => {
    const lang = language;
    if (view) {
      view.dispatch({
        effects: languageComp.reconfigure(languageExtension(lang)),
      });
    }
  });

  // Sync external value changes into editor
  $effect(() => {
    const nextVal = value;
    if (view && !updatingFromEditor && view.state.doc.toString() !== nextVal) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: nextVal },
      });
    }
  });

  onDestroy(() => {
    view?.destroy();
    view = null;
  });
</script>

<div
  bind:this={hostEl}
  class="inset-surface overflow-auto p-1"
  style="min-height: {minHeight}; max-height: 620px;"
></div>
