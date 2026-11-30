// The saved-genes dashboard (Go app only): folder cards and gene cards for the open folder, a breadcrumb
// path, "New folder", sort, and Delete all. Genes are saved automatically when their page opens. Folders
// are labels only: moving a gene or folder never moves or copies gene data. "Move to…" and drag-and-drop
// call the same Go functions, which check every rule (depth, no loops, unique names).
import type {
  IpcResult,
  LibraryApi,
  LibraryFolder,
  LibraryGene,
  LibrarySort,
  LibraryView,
} from '../../shared/types';
import { ago, fmt, h, setChildren } from '../dom';

/** What the dashboard needs from the app. */
export interface LibraryDeps {
  api: LibraryApi;
  openGene: (geneId: string) => void;
  toast: (message: string) => void;
  /** The folder and sort the dashboard shows; kept by the app so they survive leaving the home page. */
  state: { folderId: string; sort: LibrarySort };
}

/** What is being dragged right now (set on dragstart, cleared on dragend). */
type Drag = { type: 'gene'; geneId: string; from: string } | { type: 'folder'; id: string };
let dragging: Drag | null = null;

const MAX_FOLDER_NAME = 40;

/** Formats a byte count ("812 KB", "3.4 MB"). */
export function fmtBytes(n: number): string {
  if (n < 1024) return `${fmt(n)} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

/** "1 gene" / "3 genes". */
function plural(n: number, word: string): string {
  return `${fmt(n)} ${word}${n === 1 ? '' : 's'}`;
}

/** A button that needs a second click within 4 seconds to confirm (used for deleting). */
function confirmButton(
  label: string,
  confirmLabel: string,
  ariaLabel: string,
  onConfirm: () => void,
): HTMLButtonElement {
  let timer: ReturnType<typeof setTimeout> | null = null;
  const button = h('button', { class: 'btn danger', type: 'button', 'aria-label': ariaLabel }, label);
  button.addEventListener('click', () => {
    if (timer === null) {
      button.textContent = confirmLabel;
      timer = setTimeout(() => {
        timer = null;
        button.textContent = label;
      }, 4000);
      return;
    }
    clearTimeout(timer);
    timer = null;
    button.textContent = label;
    onConfirm();
  });
  return button;
}

/** One dialog action. onClick returns false to keep the dialog open (for example when a name is taken). */
interface DialogAction {
  label: string;
  primary?: boolean;
  danger?: boolean;
  onClick: () => boolean | void | Promise<boolean | void>;
}

/** Opens a modal dialog (native <dialog>: focus stays inside and Esc closes it). Focus returns to opener. */
function openDialog(
  title: string,
  body: Node[],
  actions: DialogAction[],
  opener: HTMLElement | null,
): HTMLDialogElement {
  const dialog = h('dialog', { class: 'lib-dialog', 'aria-label': title });
  const buttons = actions.map((a) => {
    const b = h(
      'button',
      { class: `btn${a.primary ? ' primary' : ''}${a.danger ? ' danger' : ''}`, type: 'button' },
      a.label,
    );
    b.addEventListener('click', () => {
      void (async () => {
        if ((await a.onClick()) !== false) dialog.close();
      })();
    });
    return b;
  });
  const cancel = h('button', { class: 'btn', type: 'button', onclick: () => dialog.close() }, 'Cancel');
  dialog.append(h('h3', {}, title), ...body, h('div', { class: 'lib-dialog-actions' }, cancel, ...buttons));
  dialog.addEventListener('close', () => {
    dialog.remove();
    opener?.focus();
  });
  document.body.append(dialog);
  dialog.showModal();
  return dialog;
}

/** Builds the dashboard card. It loads itself and redraws after every change. */
export function libraryCard(deps: LibraryDeps): HTMLElement {
  const { api, state, toast } = deps;
  const sort = h(
    'select',
    { 'aria-label': 'Sort saved genes' },
    h('option', { value: 'recent' }, 'Recently opened'),
    h('option', { value: 'name' }, 'Name (A to Z)'),
    h('option', { value: 'size' }, 'Size (largest first)'),
    h('option', { value: 'oldest' }, 'Oldest data first'),
  );
  sort.value = state.sort;
  sort.addEventListener('change', () => {
    state.sort = sort.value as LibrarySort;
    void render();
  });
  const deleteAll = confirmButton('Delete all', 'Click again to delete all', 'Delete all saved genes', () => {
    void act(api.deleteAll(), 'Deleted every saved gene. Your folders are kept.');
  });
  const toolbar = h('div', { class: 'lib-toolbar' });
  const storage = h('p', { class: 'muted lib-storage' });
  const empty = h('p', { class: 'lib-empty' });
  const grid = h('ul', { class: 'lib-grid', 'aria-label': 'Saved genes and folders' });
  const root = h(
    'section',
    { class: 'card lib', 'aria-labelledby': 'lib-title' },
    h(
      'div',
      { class: 'lib-head' },
      h('h2', { id: 'lib-title' }, 'Your saved genes'),
      h('div', { class: 'lib-controls' }, h('label', { class: 'lib-field' }, 'Sort ', sort), deleteAll),
    ),
    toolbar,
    storage,
    empty,
    grid,
  );

  /** Shows an error result as a toast; returns true on success. */
  const ok = <T>(r: IpcResult<T>): r is { ok: true; value: T } => {
    if (!r.ok) toast(r.error.message);
    return r.ok;
  };
  /** Runs a change, shows a message, and redraws. */
  const act = async <T>(p: Promise<IpcResult<T>>, message?: string): Promise<boolean> => {
    const r = await p;
    if (ok(r) && message) toast(message);
    await render();
    return r.ok;
  };
  /** Opens a folder ("" = top level). */
  const navigate = (id: string): void => {
    state.folderId = id;
    void render();
  };

  /** Lets a card or breadcrumb accept dropped genes and folders (drop = move into that folder). */
  const dropTarget = (node: HTMLElement, targetId: string): void => {
    const allowed = (): boolean =>
      dragging !== null && (dragging.type === 'gene' ? targetId !== dragging.from : targetId !== dragging.id);
    node.addEventListener('dragover', (e) => {
      if (!allowed()) return;
      e.preventDefault();
      node.classList.add('drop-target');
    });
    node.addEventListener('dragleave', () => node.classList.remove('drop-target'));
    node.addEventListener('drop', (e) => {
      e.preventDefault();
      node.classList.remove('drop-target');
      const item = dragging;
      const can = allowed();
      dragging = null;
      if (!item || !can) return;
      if (item.type === 'gene') void act(api.moveGene(item.geneId, item.from, targetId));
      else void act(api.moveFolder(item.id, targetId));
    });
  };
  /** Makes a card draggable. */
  const draggable = (node: HTMLElement, payload: Drag, text: string): void => {
    node.draggable = true;
    node.addEventListener('dragstart', (e) => {
      dragging = payload;
      if (e.dataTransfer) {
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', text);
      }
      node.classList.add('is-dragging');
    });
    node.addEventListener('dragend', () => {
      dragging = null;
      node.classList.remove('is-dragging');
      document.querySelectorAll('.drop-target').forEach((n) => n.classList.remove('drop-target'));
    });
  };

  /** Dialog asking for a folder name; submit returns false to keep it open. */
  const nameDialog = (
    title: string,
    initial: string,
    submitLabel: string,
    opener: HTMLElement,
    submit: (name: string) => Promise<boolean>,
  ): void => {
    const input = h('input', {
      type: 'text',
      class: 'lib-input',
      maxlength: MAX_FOLDER_NAME,
      'aria-label': 'Folder name',
    });
    input.value = initial;
    const dialog = openDialog(
      title,
      [input],
      [{ label: submitLabel, primary: true, onClick: () => submit(input.value) }],
      opener,
    );
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') dialog.querySelector<HTMLButtonElement>('.btn.primary')?.click();
    });
    input.focus();
    input.select();
  };

  /** Dialog to tick which folders a gene is in (none = top level). */
  const geneFoldersDialog = async (g: LibraryGene, opener: HTMLElement): Promise<void> => {
    const r = await api.geneFolderOptions(g.geneId);
    if (!ok(r)) return;
    const { folders, selected } = r.value;
    if (folders.length === 0) {
      openDialog(
        `Folders for ${g.symbol}`,
        [h('p', { class: 'muted' }, 'You have no folders yet. Use "New folder" first.')],
        [],
        opener,
      );
      return;
    }
    const boxes = folders.map((f) => {
      const box = h('input', { type: 'checkbox', value: f.id });
      box.checked = selected.includes(f.id);
      return h(
        'label',
        { class: 'lib-choice', style: `padding-left:${f.depth * 14}px` },
        box,
        h('span', {}, f.label),
      );
    });
    openDialog(
      `Folders for ${g.symbol}`,
      [
        h(
          'p',
          { class: 'muted' },
          'A gene can be in several folders. With none ticked it stays at the top level.',
        ),
        h('div', { class: 'lib-list' }, ...boxes),
      ],
      [
        {
          label: 'Save',
          primary: true,
          onClick: async () => {
            const ids = boxes
              .map((b) => b.querySelector('input'))
              .filter((i): i is HTMLInputElement => !!i?.checked)
              .map((i) => i.value);
            return act(api.setGeneFolders(g.geneId, ids));
          },
        },
      ],
      opener,
    );
  };

  /** Dialog to pick where a folder goes; places it cannot go are not offered. */
  const moveFolderDialog = async (f: LibraryFolder, opener: HTMLElement): Promise<void> => {
    const r = await api.folderMoveOptions(f.id);
    if (!ok(r)) return;
    const choices: HTMLLabelElement[] = [];
    if (r.value.topLevel) choices.push(radio('', 'All genes (top level)', 0));
    for (const o of r.value.folders) choices.push(radio(o.id, o.label, o.depth));
    if (choices.length === 0) {
      openDialog(
        `Move "${f.name}" to…`,
        [h('p', { class: 'muted' }, 'There is nowhere else this folder can go.')],
        [],
        opener,
      );
      return;
    }
    choices[0]?.querySelector('input')?.setAttribute('checked', '');
    openDialog(
      `Move "${f.name}" to…`,
      [h('div', { class: 'lib-list' }, ...choices)],
      [
        {
          label: 'Move',
          primary: true,
          onClick: async () => {
            const picked = choices.map((c) => c.querySelector('input')).find((i) => i?.checked);
            if (!picked) return false;
            return act(api.moveFolder(f.id, picked.value));
          },
        },
      ],
      opener,
    );
  };
  /** One radio choice in the move dialog. */
  const radio = (id: string, label: string, depth: number): HTMLLabelElement =>
    h(
      'label',
      { class: 'lib-choice', style: `padding-left:${depth * 14}px` },
      h('input', { type: 'radio', name: 'move-to', value: id }),
      h('span', {}, label),
    );

  /** Dialog asking whether to delete only the folder or also what is inside it. */
  const deleteFolderDialog = async (f: LibraryFolder, opener: HTMLElement): Promise<void> => {
    const r = await api.previewDeleteFolder(f.id);
    if (!ok(r)) return;
    const { subfolders, genes } = r.value;
    const parts: string[] = [];
    if (subfolders > 0) parts.push(plural(subfolders, 'subfolder'));
    if (genes.length > 0) parts.push(`${plural(genes.length, 'saved gene')} (${genes.join(', ')})`);
    const actions: DialogAction[] = [
      {
        label: 'Delete folder only',
        danger: true,
        onClick: () =>
          act(api.deleteFolder(f.id, false), `Deleted the folder "${f.name}". Its genes are still saved.`),
      },
    ];
    if (parts.length > 0)
      actions.push({
        label: genes.length > 0 ? 'Delete folder and its genes' : 'Delete folder and everything inside',
        danger: true,
        onClick: () =>
          act(api.deleteFolder(f.id, true), `Deleted the folder "${f.name}" and what was only inside it.`),
      });
    openDialog(
      `Delete "${f.name}"?`,
      [
        h(
          'p',
          {},
          'Deleting only the folder keeps your genes: its subfolders move up one level and its genes stay saved.',
        ),
        parts.length > 0
          ? h(
              'p',
              {},
              `Inside it (and in no other folder): ${parts.join(' and ')}. Deleting everything also deletes that saved gene data, and it cannot be brought back.`,
            )
          : null,
      ].filter((n): n is HTMLParagraphElement => n !== null),
      actions,
      opener,
    );
  };

  /** The "All genes > Cancer > Breast" path; earlier steps are buttons and accept drops. */
  const breadcrumbs = (v: LibraryView): HTMLElement => {
    const items = v.breadcrumbs.map((c, i) => {
      if (i === v.breadcrumbs.length - 1)
        return h('li', {}, h('span', { class: 'lib-crumb-current', 'aria-current': 'page' }, c.name));
      const b = h('button', { class: 'lib-crumb', type: 'button', onclick: () => navigate(c.id) }, c.name);
      dropTarget(b, c.id);
      return h('li', {}, b);
    });
    return h('nav', { 'aria-label': 'Folder path' }, h('ol', { class: 'lib-crumbs' }, ...items));
  };

  /** One folder card: open, rename, move, delete; draggable; accepts drops. */
  const folderCard = (f: LibraryFolder): HTMLElement => {
    const facts = [
      plural(f.allGenes, 'gene') + (f.allGenes !== f.genes ? ` (${fmt(f.genes)} directly here)` : ''),
      plural(f.subfolders, 'subfolder'),
      f.allGenes > 0 ? `${fmtBytes(f.bytes)} saved` : 'Nothing saved yet',
    ];
    const card = h(
      'li',
      { class: 'lib-card folder-card', 'data-folder': f.id },
      h(
        'div',
        { class: 'lib-card-head' },
        h('h3', {}, f.name),
        h('span', { class: 'badge neutral' }, 'Folder'),
      ),
      h('ul', { class: 'lib-facts' }, ...facts.map((t) => h('li', {}, t))),
      h(
        'div',
        { class: 'lib-actions' },
        h(
          'button',
          {
            class: 'btn primary',
            type: 'button',
            'aria-label': `Open folder ${f.name}`,
            onclick: () => navigate(f.id),
          },
          'Open',
        ),
        h(
          'button',
          {
            class: 'btn',
            type: 'button',
            'aria-label': `Rename folder ${f.name}`,
            onclick: (e: Event) =>
              nameDialog(
                `Rename "${f.name}"`,
                f.name,
                'Rename',
                e.currentTarget as HTMLElement,
                async (name) => {
                  const r = await api.renameFolder(f.id, name);
                  if (!ok(r)) return false;
                  await render();
                  return true;
                },
              ),
          },
          'Rename',
        ),
        h(
          'button',
          {
            class: 'btn',
            type: 'button',
            'aria-label': `Move folder ${f.name}`,
            onclick: (e: Event) => void moveFolderDialog(f, e.currentTarget as HTMLElement),
          },
          'Move to…',
        ),
        h(
          'button',
          {
            class: 'btn danger',
            type: 'button',
            'aria-label': `Delete folder ${f.name}`,
            onclick: (e: Event) => void deleteFolderDialog(f, e.currentTarget as HTMLElement),
          },
          'Delete',
        ),
      ),
    );
    card.addEventListener('dblclick', (e) => {
      if (!(e.target instanceof HTMLButtonElement)) navigate(f.id);
    });
    draggable(card, { type: 'folder', id: f.id }, f.name);
    dropTarget(card, f.id);
    return card;
  };

  /** One saved gene card: open, refresh, folders, delete; draggable into folders. */
  const geneCard = (g: LibraryGene, current: string): HTMLElement => {
    const facts = [
      `Saved ${ago(Date.parse(g.fetchedAt))}`,
      `Opened ${ago(Date.parse(g.lastOpenedAt))}`,
      g.files > 0 ? `${fmtBytes(g.bytes)} in ${plural(g.files, 'file')}` : 'No data saved yet',
      g.inFolders.length > 0 ? `In ${g.inFolders.join(', ')}` : null,
    ].filter((t): t is string => t !== null);
    const card = h(
      'li',
      { class: 'lib-card', 'data-gene': g.geneId },
      h(
        'div',
        { class: 'lib-card-head' },
        h('h3', {}, g.symbol),
        h('span', { class: 'lib-species' }, g.species),
        g.outOfDate
          ? h(
              'span',
              {
                class: 'badge warn',
                title:
                  'Downloaded more than 7 days ago. Refresh gets the latest data; old data is never deleted for its age.',
              },
              'Out of date',
            )
          : null,
      ),
      h('p', { class: 'muted lib-name' }, g.name || 'name not available'),
      h('ul', { class: 'lib-facts' }, ...facts.map((t) => h('li', {}, t))),
      h(
        'div',
        { class: 'lib-actions' },
        h(
          'button',
          {
            class: 'btn primary',
            type: 'button',
            'aria-label': `Open ${g.symbol}`,
            onclick: () => deps.openGene(g.geneId),
          },
          'Open',
        ),
        h(
          'button',
          {
            class: 'btn',
            type: 'button',
            'aria-label': `Refresh ${g.symbol} (download the latest data)`,
            onclick: (e: Event) => {
              const b = e.currentTarget as HTMLButtonElement;
              b.disabled = true;
              b.textContent = 'Refreshing…';
              void act(api.refresh(g.geneId), `${g.symbol} is up to date.`);
            },
          },
          'Refresh',
        ),
        h(
          'button',
          {
            class: 'btn',
            type: 'button',
            'aria-label': `Choose the folders for ${g.symbol}`,
            onclick: (e: Event) => void geneFoldersDialog(g, e.currentTarget as HTMLElement),
          },
          'Folders…',
        ),
        confirmButton('Delete', 'Click again to delete', `Delete ${g.symbol}`, () => {
          void act(api.deleteGene(g.geneId), `Deleted ${g.symbol} and its saved data.`);
        }),
      ),
    );
    draggable(card, { type: 'gene', geneId: g.geneId, from: current }, g.symbol);
    return card;
  };

  /** Loads the open folder and redraws everything. */
  async function render(): Promise<void> {
    const r = await api.view(state.folderId, state.sort);
    if (!r.ok && state.folderId !== '') {
      state.folderId = ''; // the folder was deleted (or never existed): go back to the top
      return render();
    }
    if (!ok(r)) return;
    const v = r.value;
    setChildren(
      toolbar,
      breadcrumbs(v),
      h(
        'button',
        {
          class: 'btn small',
          type: 'button',
          id: 'new-folder',
          onclick: (e: Event) =>
            nameDialog(
              v.current ? 'New folder inside this one' : 'New folder',
              '',
              'Create',
              e.currentTarget as HTMLElement,
              async (name) => {
                const res = await api.createFolder(name, v.current);
                if (!ok(res)) return false;
                await render();
                return true;
              },
            ),
        },
        'New folder',
      ),
    );
    deleteAll.hidden = v.totalGenes === 0;
    storage.textContent =
      v.totalGenes === 0
        ? ''
        : `${plural(v.totalGenes, 'saved gene')}, ${fmtBytes(v.totalBytes)} in total. Genes are saved automatically when you open them, and stay until you delete them.`;
    const nothing = v.genes.length === 0 && v.subfolders.length === 0;
    empty.hidden = !nothing;
    empty.textContent =
      v.current !== ''
        ? 'This folder is empty. Drag a gene here, or use "Folders…" on a gene card.'
        : 'No saved genes yet. Open a gene and it is saved here automatically, so it opens instantly next time, even offline.';
    setChildren(grid, ...v.subfolders.map(folderCard), ...v.genes.map((g) => geneCard(g, v.current)));
  }

  void render();
  return root;
}
