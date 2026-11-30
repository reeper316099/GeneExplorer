// Go (Wails) shell only: provides `window.geneExplorer` on top of the Go bindings, with exactly the same
// surface the Electron preload exposes. Under Electron the preload has already defined it, so this does nothing.
import type { AlignResult } from '../bio/align';
import type {
  AppError,
  AppInfo,
  CacheInfo,
  CacheStats,
  FetchSpec,
  FetchedPayload,
  FolderPicker,
  GeneExplorerApi,
  GoDataMethod,
  GoDataResult,
  IpcResult,
  LibraryApi,
  LibrarySort,
  LibraryView,
  MenuCommand,
  SavedGeneInfo,
  ScienceApi,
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
  LibraryView(folderId: string, sort: LibrarySort): Promise<IpcResult<LibraryView>>;
  LibraryOpenGene(gene: SavedGeneInfo, urls: string[]): Promise<GoDone>;
  LibraryCloseGene(): Promise<void>;
  LibraryRefresh(geneId: string): Promise<GoDone>;
  LibraryDeleteGene(geneId: string): Promise<GoDone>;
  LibraryDeleteAll(): Promise<GoDone>;
  FolderCreate(name: string, parent: string): Promise<IpcResult<string>>;
  FolderRename(id: string, name: string): Promise<GoDone>;
  FolderMove(id: string, to: string): Promise<GoDone>;
  FolderDelete(id: string, withContents: boolean): Promise<IpcResult<string[]>>;
  FolderPreviewDelete(id: string): Promise<IpcResult<{ subfolders: number; genes: string[] }>>;
  FolderMoveOptions(id: string): Promise<IpcResult<FolderPicker>>;
  GeneFolderOptions(geneId: string): Promise<IpcResult<FolderPicker>>;
  GeneSetFolders(geneId: string, ids: string[]): Promise<GoDone>;
  GeneMove(geneId: string, from: string, to: string): Promise<GoDone>;
  Align(jobId: string, a: string, b: string): Promise<GoAlign>;
  AlignCancel(jobId: string): Promise<void>;
}

/** The Go data methods, called by name: each takes the arguments listed in GoDataMethod's Go counterpart. */
type GoDataBridge = Record<GoDataMethod, (...args: unknown[]) => Promise<GoDataResult>>;

/** Calls one Go data method; a rejected call (bad arguments, missing runtime) becomes an error result. */
async function goData(method: GoDataMethod, args: readonly unknown[]): Promise<GoDataResult> {
  try {
    const fn = (goBridge() as unknown as GoDataBridge)[method];
    return await fn(...args);
  } catch (e) {
    const message = e instanceof Error ? e.message : typeof e === 'string' ? e : 'The request was rejected.';
    return { ok: false, error: { kind: 'invalid_request', message }, fetched: [] };
  }
}

/** The Go alignment result: the TypeScript AlignResult, plus reason "cancelled". */
type GoAlign = AlignResult | { ok: false; reason: 'cancelled'; message: string };

/** The Go aligner. A cancelled job resolves null, like the Web Worker version. */
function createScienceApi(): ScienceApi {
  return {
    align: async (jobId, a, b) => {
      try {
        const r = await goBridge().Align(jobId, a, b);
        return !r.ok && r.reason === 'cancelled' ? null : r;
      } catch {
        return { ok: false, reason: 'too_large', message: 'The alignment failed to run.' };
      }
    },
    cancelAlign: (jobId) => goBridge().AlignCancel(jobId),
    onAlignProgress: (handler) => {
      const rt = wails().runtime;
      if (!rt) return () => undefined;
      return rt.EventsOn('align:progress', (jobId, fraction) => {
        if (typeof jobId === 'string' && typeof fraction === 'number') handler(jobId, fraction);
      });
    },
  };
}

/** A Go result with nothing to return: {ok: true} or {ok: false, error}. */
type GoDone = { ok: true } | { ok: false; error: AppError };

/** Converts a Go "done" result into the IpcResult<null> the UI uses. */
async function asDone(call: () => Promise<GoDone>): Promise<IpcResult<null>> {
  return asResult(async () => {
    const r = await call();
    return r.ok ? { ok: true, value: null } : r;
  });
}

/** The saved-genes API on top of the Go bindings. */
function createLibraryApi(): LibraryApi {
  return {
    view: (folderId, sort) => asResult(() => goBridge().LibraryView(folderId, sort)),
    openGene: (gene, urls) => asDone(() => goBridge().LibraryOpenGene(gene, urls)),
    closeGene: () => goBridge().LibraryCloseGene(),
    refresh: (id) => asDone(() => goBridge().LibraryRefresh(id)),
    deleteGene: (id) => asDone(() => goBridge().LibraryDeleteGene(id)),
    deleteAll: () => asDone(() => goBridge().LibraryDeleteAll()),
    createFolder: (name, parent) => asResult(() => goBridge().FolderCreate(name, parent)),
    renameFolder: (id, name) => asDone(() => goBridge().FolderRename(id, name)),
    moveFolder: (id, to) => asDone(() => goBridge().FolderMove(id, to)),
    deleteFolder: (id, withContents) =>
      asResult(async () => {
        const r = await goBridge().FolderDelete(id, withContents);
        return r.ok ? { ok: true, value: r.value ?? [] } : r;
      }),
    previewDeleteFolder: (id) => asResult(() => goBridge().FolderPreviewDelete(id)),
    folderMoveOptions: (id) => asResult(() => goBridge().FolderMoveOptions(id)),
    geneFolderOptions: (id) => asResult(() => goBridge().GeneFolderOptions(id)),
    setGeneFolders: (id, ids) => asDone(() => goBridge().GeneSetFolders(id, ids)),
    moveGene: (id, from, to) => asDone(() => goBridge().GeneMove(id, from, to)),
  };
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
    library: createLibraryApi(),
    science: createScienceApi(),
    goData,
  };
}

const host = window as unknown as { geneExplorer?: GeneExplorerApi; go?: unknown };
if (host.geneExplorer === undefined && host.go !== undefined) host.geneExplorer = createWailsApi();
