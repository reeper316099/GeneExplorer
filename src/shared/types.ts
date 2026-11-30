// Types shared by the UI and the Go bridge (whose JSON matches them field for field).
import type { AlignResult } from '../bio/align';

/** Where a fact came from. Extended in Phase 3 with the orthology sources. */
export type SourceId = 'UniProt' | 'NCBI' | 'Ensembl' | 'AlphaFold' | 'OrthoDB' | 'App';

/** A value together with its provenance (database, record ID, fetch time in ms since epoch). */
export interface Sourced<T> {
  value: T;
  source: SourceId;
  recordId: string;
  fetchedAt: number;
  /** The exact request URL the value came from, when known (shown in the provenance popover). */
  url?: string;
}

/** Why a request failed. Typed so the UI can show a specific, friendly message for each. */
export type ErrorKind =
  | 'rate_limited'
  | 'not_found'
  | 'timeout'
  | 'blocked_host'
  | 'too_large'
  | 'network_down'
  | 'server_error'
  | 'bad_response'
  | 'cancelled'
  | 'invalid_request';

/** Error that crosses the IPC boundary; plain data only (no Error instances). */
export interface AppError {
  kind: ErrorKind;
  message: string;
  /** HTTP status when the failure came from a response (e.g. NCBI returns 400 for an unknown ID). */
  status?: number;
  host?: string;
  /** For rate_limited: how long the server asked us to wait. */
  retryAfterMs?: number;
}

/** Per-panel loading state (discriminated union, one per panel). */
export type Loadable<T> =
  | { status: 'idle' }
  | { status: 'loading'; startedAt: number }
  | { status: 'ready'; data: T; fetchedAt: number; fromCache: boolean }
  | { status: 'empty'; reason: string }
  | { status: 'error'; error: AppError };

/** Result wrapper for IPC calls: errors are returned as data, never thrown across the bridge. */
export type IpcResult<T> = { ok: true; value: T } | { ok: false; error: AppError };

export type Priority = 'user' | 'prefetch';
export type FetchKind = 'json' | 'text' | 'file';

/** What the renderer is allowed to ask for. Headers other than Accept/Content-Type are dropped by the net layer. */
export interface FetchSpec {
  url: string;
  method?: 'GET' | 'POST';
  headers?: Record<string, string>;
  /** POST body (text, usually JSON). */
  body?: string;
  priority?: Priority;
}

/** Metadata that accompanies every fetched payload (feeds provenance and the status bar). */
export interface FetchMeta {
  url: string;
  fetchedAt: number;
  fromCache: boolean;
  /** true if the entry was past its TTL and served because the network was unavailable/offline mode. */
  stale: boolean;
  bytes: number;
}

export interface FetchedPayload<T> {
  data: T;
  meta: FetchMeta;
}

export interface CacheStats {
  entries: number;
  bytes: number;
  maxBytes: number;
  hits: number;
  misses: number;
  evictions: number;
  corruptDiscarded: number;
  oldestStoredAt: number | null;
}

/** Live network state for the status bar (polled through cacheInfo). */
export interface NetStatus {
  offline: boolean;
  /** Hosts currently waiting out a Retry-After/backoff, with the epoch-ms at which they retry. */
  waiting: { host: string; retryAt: number; reason: string }[];
  inFlight: number;
}

export interface CacheInfo {
  stats: CacheStats;
  status: NetStatus;
}

export interface AppInfo {
  name: string;
  version: string;
  /** The desktop shell and its version, e.g. "Wails 2.17.1 · Go 1.27.4". */
  runtime: string;
  platform: string;
  userAgent: string;
}

export interface SaveFileSpec {
  suggestedName: string;
  /** File content: UTF-8 text, or base64 when `encoding` is 'base64' (used for PNG). */
  data: string;
  encoding: 'utf8' | 'base64';
  filters: { name: string; extensions: string[] }[];
}

export type SaveResult = { saved: true; path: string } | { saved: false };

/** Commands the Go side (menu and shortcuts) sends to the UI. */
export type MenuCommand =
  | 'focus-search'
  | 'tab-1'
  | 'tab-2'
  | 'tab-3'
  | 'tab-4'
  | 'tab-5'
  | 'export-report'
  | 'export-csv'
  | 'export-fasta'
  | 'export-png'
  | 'toggle-dark'
  | 'nav-back'
  | 'nav-forward'
  | 'show-about'
  | 'show-sources'
  | 'zoom-in'
  | 'zoom-out'
  | 'zoom-reset';

/** How the saved-genes dashboard is sorted. */
export type LibrarySort = 'recent' | 'name' | 'size' | 'oldest';

/** One saved gene card on the dashboard. Times are ISO strings from the Go side. */
export interface LibraryGene {
  geneId: string;
  symbol: string;
  name: string;
  species: string;
  bytes: number;
  files: number;
  fetchedAt: string;
  lastOpenedAt: string;
  outOfDate: boolean;
  inFolders: string[];
}

/** One folder card: its direct contents plus everything inside it (each gene counted once). */
export interface LibraryFolder {
  id: string;
  name: string;
  genes: number;
  subfolders: number;
  allGenes: number;
  bytes: number;
}

/** The dashboard for one folder ("" = top level). */
export interface LibraryView {
  current: string;
  breadcrumbs: { id: string; name: string }[];
  subfolders: LibraryFolder[];
  genes: LibraryGene[];
  sort: LibrarySort;
  totalGenes: number;
  totalBytes: number;
}

/** Folders offered in the "Folders…" and "Move to…" dialogs. */
export interface FolderPicker {
  folders: { id: string; label: string; depth: number }[];
  selected: string[];
  topLevel: boolean;
}

/** What the page tells the Go side about a gene when it opens. */
export interface SavedGeneInfo {
  geneId: string;
  symbol: string;
  name: string;
  taxonId: string;
  species: string;
}

/** Science code that runs in Go. */
export interface ScienceApi {
  /** Aligns two protein sequences; resolves null if cancelled. */
  align(jobId: string, a: string, b: string): Promise<AlignResult | null>;
  cancelAlign(jobId: string): Promise<void>;
  /** Progress events for running alignments; returns an unsubscribe function. */
  onAlignProgress(handler: (jobId: string, fraction: number) => void): () => void;
}

/** Saved genes and folders. */
export interface LibraryApi {
  view(folderId: string, sort: LibrarySort): Promise<IpcResult<LibraryView>>;
  openGene(gene: SavedGeneInfo, loadedUrls: string[]): Promise<IpcResult<null>>;
  closeGene(): Promise<void>;
  refresh(geneId: string): Promise<IpcResult<null>>;
  deleteGene(geneId: string): Promise<IpcResult<null>>;
  deleteAll(): Promise<IpcResult<null>>;
  createFolder(name: string, parentId: string): Promise<IpcResult<string>>;
  renameFolder(id: string, name: string): Promise<IpcResult<null>>;
  moveFolder(id: string, toId: string): Promise<IpcResult<null>>;
  deleteFolder(id: string, withContents: boolean): Promise<IpcResult<string[]>>;
  previewDeleteFolder(id: string): Promise<IpcResult<{ subfolders: number; genes: string[] }>>;
  folderMoveOptions(id: string): Promise<IpcResult<FolderPicker>>;
  geneFolderOptions(geneId: string): Promise<IpcResult<FolderPicker>>;
  setGeneFolders(geneId: string, folderIds: string[]): Promise<IpcResult<null>>;
  moveGene(geneId: string, fromId: string, toId: string): Promise<IpcResult<null>>;
}

/** Data methods the Go bridge offers (Go app only): the GeneApi requests, gene lookup, panel loaders, comparison and overlay. */
export type GoDataMethod =
  | 'ApiGetUniProt'
  | 'ApiSearchUniProtText'
  | 'ApiSearchUniProtSymbolAny'
  | 'ApiSearchUniProtGeneId'
  | 'ApiSearchUniProtEnsembl'
  | 'ApiSearchUniProtSymbol'
  | 'ApiGetTranscripts'
  | 'ApiGetSequenceInfo'
  | 'ApiGetIsoformFasta'
  | 'ApiSearchTaxa'
  | 'ApiSearchTaxaUniProt'
  | 'ApiGetNcbiGene'
  | 'ApiGetNcbiGeneBySymbol'
  | 'ApiGetNcbiGeneByAccession'
  | 'ApiGetNcbiOrthologs'
  | 'ApiGetNcbiTaxon'
  | 'ApiGetTaxaLineages'
  | 'ApiGetAlphaFold'
  | 'ApiGetAlphaFoldModels'
  | 'ApiGetStructureFile'
  | 'ApiSearchOrthoDb'
  | 'ApiGetOrthoDbGroup'
  | 'ApiGetOrthoDbOrthologs'
  | 'Resolve'
  | 'LoadStructure'
  | 'LoadIsoformSequence'
  | 'LoadNcbiOrthologs'
  | 'LoadOrthoDb'
  | 'Compare'
  | 'Overlay';

/** What a Go data method returns: the finished value (or an error) plus every fetch it made. */
export type GoDataResult =
  { ok: true; value: unknown; fetched: FetchMeta[] } | { ok: false; error: AppError; fetched: FetchMeta[] };

/** What the Go bridge offers the UI as `window.geneExplorer` (built by src/platform/wails-bridge.ts). */
export interface GeneExplorerApi {
  cancel(requestId: string): Promise<void>;
  cacheInfo(): Promise<CacheInfo>;
  clearCache(): Promise<IpcResult<CacheStats>>;
  saveFile(spec: SaveFileSpec): Promise<IpcResult<SaveResult>>;
  /** Opens the system print dialog for the report the page is showing (macOS offers "Save as PDF" there). */
  printReport(): Promise<IpcResult<null>>;
  openExternal(url: string): Promise<IpcResult<true>>;
  getAppInfo(): Promise<AppInfo>;
  /** Receive-only channel for menu/shortcut commands; returns an unsubscribe function. */
  onMenuCommand(handler: (command: MenuCommand) => void): () => void;
  /** Saved genes and folders. */
  library: LibraryApi;
  /** Alignment in Go. */
  science: ScienceApi;
  /** Data methods in Go; args follow the Go method's parameters (after the request ID). */
  goData: (method: GoDataMethod, args: readonly unknown[]) => Promise<GoDataResult>;
}
