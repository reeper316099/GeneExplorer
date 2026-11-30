// Go (Wails) shell only: provides `window.geneExplorer` on top of the Go bindings, with exactly the same
// surface the Electron preload exposes. Under Electron the preload has already defined it, so this does nothing.
import type {
  AppError,
  AppInfo,
  CacheInfo,
  CacheStats,
  FetchSpec,
  FetchedPayload,
  GeneExplorerApi,
  IpcResult,
  MenuCommand,
  SaveFileSpec,
  SaveResult,
} from '../shared/types';

/** The methods the Go `bridge.Bridge` struct exposes (see goport/internal/bridge). */
interface GoBridge {
  FetchJSON(requestId: string, spec: FetchSpec): Promise<IpcResult<FetchedPayload<unknown>>>;
  FetchText(requestId: string, spec: FetchSpec): Promise<IpcResult<FetchedPayload<string>>>;
  Cancel(requestId: string): Promise<void>;
  CacheInfo(): Promise<CacheInfo>;
  ClearCache(): Promise<IpcResult<CacheStats>>;
  SaveFile(spec: SaveFileSpec): Promise<IpcResult<SaveResult>>;
  PrintPDF(suggestedName: string): Promise<IpcResult<SaveResult>>;
  OpenExternal(url: string): Promise<IpcResult<true>>;
  AppInfo(): Promise<AppInfo>;
}

/** What the Wails runtime adds to window. */
interface WailsGlobals {
  go?: { bridge?: { Bridge?: GoBridge } };
  runtime?: { EventsOn(name: string, callback: (...data: unknown[]) => void): () => void };
}

const MENU_COMMANDS: readonly MenuCommand[] = [
  'focus-search',
  'tab-1',
  'tab-2',
  'tab-3',
  'tab-4',
  'tab-5',
  'export-report',
  'export-csv',
  'export-fasta',
  'export-png',
  'toggle-dark',
  'nav-back',
  'nav-forward',
  'show-about',
  'show-sources',
];

/** True if the value is one of the known menu commands. */
function isMenuCommand(v: unknown): v is MenuCommand {
  return typeof v === 'string' && (MENU_COMMANDS as readonly string[]).includes(v);
}

/** The Wails globals, typed. */
function wails(): WailsGlobals {
  return window as unknown as WailsGlobals;
}

/** The Go bridge; throws if the Wails runtime is missing. */
function goBridge(): GoBridge {
  const b = wails().go?.bridge?.Bridge;
  if (!b) throw new Error('The Go bridge is not available.');
  return b;
}

/** Runs a bridge call that returns an IpcResult, turning a rejected call into an error result. */
async function asResult<T>(call: () => Promise<IpcResult<T>>): Promise<IpcResult<T>> {
  try {
    return await call();
  } catch (e) {
    const error: AppError = {
      kind: 'invalid_request',
      message: e instanceof Error ? e.message : typeof e === 'string' ? e : 'The request was rejected.',
    };
    return { ok: false, error };
  }
}

/** Builds the GeneExplorerApi on top of the Go bindings (looked up on each call, so load order does not matter). */
export function createWailsApi(): GeneExplorerApi {
  return {
    fetchJson: (id, spec) => asResult(() => goBridge().FetchJSON(id, spec)),
    fetchText: (id, spec) => asResult(() => goBridge().FetchText(id, spec)),
    cancel: (id) => goBridge().Cancel(id),
    cacheInfo: () => goBridge().CacheInfo(),
    clearCache: () => asResult(() => goBridge().ClearCache()),
    saveFile: (spec) => asResult(() => goBridge().SaveFile(spec)),
    printPdf: (name) => asResult(() => goBridge().PrintPDF(name)),
    openExternal: (url) => asResult(() => goBridge().OpenExternal(url)),
    getAppInfo: () => goBridge().AppInfo(),
    onMenuCommand: (handler) => {
      const rt = wails().runtime;
      if (!rt) return () => undefined;
      return rt.EventsOn('menu:command', (c) => {
        if (isMenuCommand(c)) handler(c);
      });
    },
  };
}

const host = window as unknown as { geneExplorer?: GeneExplorerApi; go?: unknown };
if (host.geneExplorer === undefined && host.go !== undefined) host.geneExplorer = createWailsApi();
