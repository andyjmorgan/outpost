import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { SheetOverlay } from "../ui/components/dialog";
import { CornerLeftUp, Eye, EyeOff, Home, RefreshCw, X } from "lucide-react";
import { Button } from "../ui/components/button";
import { Input, inputClassName } from "../ui/components/input";
import { DirectoryTree } from "../fabric/DirectoryTree";
import { baseName, isAbsolutePath, isWithinPath, normalizePath, parentPath, type DirEntry, type DirNode } from "../fabric/host";
import type { HostConnection } from "../outpost/connection";
import { cn, tilde } from "../lib";
import { FileView } from "../session/FileView";
import { useFileActions, useNewFolder, type FileActions } from "./FileActions";

// Choosing a folder on a machine, or, with nothing to choose, browsing its files. It takes the
// whole screen on a phone and slides in from the right on a desktop, because a folder tree needs
// room; in a desktop session's side pane it is drawn in place. The tree itself is Fabric's.

/** The machine's folders as the tree reads them: one listing per folder, cached, again on force. */
function useHostFs(conn: HostConnection | undefined) {
  const [dirs, setDirs] = useState<Record<string, DirNode>>({});
  const asked = useRef(new Map<string, symbol>());
  const owner = useRef(conn);
  if (owner.current !== conn) {
    // Another machine: its tree never shows the last one's folders.
    owner.current = conn;
    asked.current = new Map();
    if (Object.keys(dirs).length) setDirs({});
  }
  const load = useCallback(
    (path: string, force?: boolean) => {
      if (!conn || (!force && asked.current.has(path))) return;
      // A listing from before a change must not overwrite the refresh after it.
      const request = Symbol();
      asked.current.set(path, request);
      const put = (update: (prev: DirNode | undefined) => DirNode) => {
        if (asked.current.get(path) !== request) return;
        setDirs((all) => ({ ...all, [path]: update(all[path]) }));
      };
      put((prev) => ({ ...prev, loading: true }));
      conn
        .call("files.list", {
          path,
          allowOutsideHome: true,
          includeDotNames: true,
        })
        .then(
          (res) =>
            put(() => ({
              loading: false,
              entries: res.entries.map((e): DirEntry => ({
                fileName: e.name,
                isDirectory: e.isDir,
                isFile: !e.isDir,
              })),
            })),
          (error: Error) => {
            if (asked.current.get(path) !== request) return;
            put((prev) => ({
              loading: false,
              entries: prev?.entries,
              error: error.message,
            }));
            asked.current.delete(path);
          },
        );
    },
    [conn],
  );
  return { dirs, load };
}


export function FolderPanel({
  conn,
  home,
  initial,
  recent,
  onClose,
  onChoose,
  title = "Choose a folder",
  inline,
  shown,
  actions,
  sessionFolders,
}: {
  conn: HostConnection;
  home: string;
  initial: string;
  recent: string[];
  onClose: () => void;
  /** Left out, the panel is a browser: files open to be read and nothing is chosen. */
  onChoose?: (path: string) => void;
  title?: string;
  /** Drawn in place, in a desktop session's side pane, rather than as a panel of its own. */
  inline?: boolean;
  /** In the side pane: whether its tab is in view. The open file is read again each time it is. */
  shown?: boolean;
  /** Pickers offer only New folder. The Files browser also offers the other file actions. */
  actions?: FileActions;
  /** Folders sessions on this machine work in: removing or renaming one warns first. */
  sessionFolders?: readonly string[];
}) {
  const browsing = !onChoose;
  const [file, setFile] = useState<{
    path: string;
    text?: string;
    note?: string;
  } | null>(null);
  // Reading the same file again keeps what is shown until the new text arrives.
  const openFile = (path: string, again = false) => {
    setFile((f) => (again && f?.path === path ? f : { path }));
    conn
      .call("files.read", { path, allowOutsideHome: true, maxBytes: 262144 })
      .then(
        (r) =>
          setFile((f) =>
            f?.path !== path
              ? f
              : !r.exists
                ? { path, note: "This file is not there any more." }
                : r.content.includes("\u0000")
                  ? { path, note: `Not text (${r.size.toLocaleString()} bytes).` }
                  : {
                      path,
                      text: r.content,
                      note: r.truncated
                        ? `Showing the first 256 KiB of ${r.size.toLocaleString()} bytes.`
                        : undefined,
                    },
          ),
        (e: Error) =>
          setFile((f) => (f?.path === path ? { path, note: e.message } : f)),
      );
  };
  // Read again, when the tab comes back into view or on Refresh: the folder, and the open file.
  const reread = useRef(() => {});
  reread.current = () => {
    load(chosen || base, true);
    if (file) openFile(file.path, true);
  };
  useEffect(() => {
    if (shown) reread.current();
  }, [shown]);
  const { dirs, load } = useHostFs(conn);
  const [path, setPath] = useState(() => normalizePath(initial));
  // Browsing starts in the supplied folder; the picker keeps its wider view.
  const [base, setBase] = useState(() =>
    browsing
      ? normalizePath(initial)
      : home && isWithinPath(initial, home)
        ? normalizePath(home)
        : parentPath(initial),
  );
  // Dot-files are shown from the start: on a development machine they are half of what matters.
  const [showHidden, setShowHidden] = useState(true);
  const chosen = normalizePath(path.trim());
  const parent = parentPath(base);
  const newFolder = useNewFolder({
    conn, home, folder: chosen, enabled: !!actions?.mkdir && !file,
    onCreated: (created) => {
      // Show the new row even when its parent was collapsed or typed into the path field.
      const dir = parentPath(created);
      setBase(dir);
      setPath(created);
      if (baseName(created).startsWith(".")) setShowHidden(true);
      load(dir, true);
    },
  });
  const pathInput = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    // Keep the selected folder's name visible at the end of long paths.
    const input = pathInput.current;
    if (input && input !== document.activeElement) input.scrollLeft = input.scrollWidth;
  }, [path, newFolder.open]);
  const ops = useFileActions({
    conn,
    actions: browsing && !newFolder.open ? actions : undefined,
    folder: chosen || base,
    sessionFolders,
    reload: (dir) => load(dir, true),
    onGone: (gone, to) => {
      const inside = (p: string) => isWithinPath(p, gone);
      setFile((f) => (f && inside(f.path) ? null : f));
      if (inside(chosen)) setPath(to ?? parentPath(gone));
      if (inside(base)) setBase(to ?? parentPath(gone));
    },
  });
  const jump = (to: string) => {
    setPath(to);
    if (!isWithinPath(to.trim(), base)) setBase(normalizePath(to.trim()));
  };
  const body = (
    <>
          <div className="space-y-2 border-b border-border bg-elevated/60 px-2 py-1.5 sm:px-4" hidden={newFolder.open}>
            <div className="flex items-center gap-1">
              <Button
                variant="ghost"
                size="icon"
                aria-label="Up one folder"
                title={parent === base ? "At the top" : `Up to ${parent}`}
                disabled={parent === base}
                onClick={() => (setBase(parent), setPath(parent))}
                // Still hoverable when disabled, so "At the top" can be read.
                className="disabled:pointer-events-auto disabled:cursor-default"
              >
                <CornerLeftUp />
              </Button>
              <Input
                ref={pathInput}
                aria-label="Folder path"
                className="min-w-0 flex-1 font-mono text-xs"
                spellCheck={false}
                autoCapitalize="off"
                autoCorrect="off"
                value={path}
                onChange={(e) => jump(e.target.value)}
                // Enter goes to the typed folder, as a file dialog does: typing alone keeps the
                // tree where it is while the path is still inside it.
                onKeyDown={(e) => {
                  if (e.key !== "Enter" || e.nativeEvent.isComposing || !isAbsolutePath(chosen)) return;
                  e.preventDefault();
                  setFile(null);
                  setBase(chosen);
                  load(chosen, true);
                }}
              />
              <Button
                variant="ghost"
                size="icon"
                aria-label="Home folder"
                title="Home folder"
                onClick={() => (setBase(normalizePath(home || "/")), setPath(normalizePath(home || "/")))}
              >
                <Home />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                role="switch"
                aria-checked={showHidden}
                aria-label="Show hidden entries"
                title="Show hidden entries"
                onClick={() => setShowHidden((v) => !v)}
              >
                {showHidden ? (
                  <Eye />
                ) : (
                  <EyeOff />
                )}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Refresh"
                title="Read the folder again"
                onClick={() => reread.current()}
              >
                <RefreshCw />
              </Button>
              {newFolder.button}
              {ops.uploadButton}
            </div>
            {recent.length > 0 && (
              <select
                aria-label="Recent folders"
                value={recent.includes(chosen) ? chosen : ""}
                onChange={(e) => e.target.value && jump(e.target.value)}
                className={cn(inputClassName, "min-w-0 cursor-pointer truncate px-1.5 font-mono text-xs text-muted-foreground hover:text-foreground")}
              >
                <option value="" disabled>
                  Recent folders…
                </option>
                {recent.map((dir) => (
                  <option key={dir} value={dir} title={dir}>
                    {tilde(dir, home)}
                  </option>
                ))}
              </select>
            )}
          </div>
          {newFolder.form}
          {ops.statusLine}
          {file && (
            <div className="flex min-h-0 flex-1 flex-col">
              <button
                type="button"
                onClick={() => setFile(null)}
                className="flex cursor-pointer items-center gap-2 border-b border-border px-4 py-2 text-left font-mono text-xs text-muted-foreground hover:text-foreground sm:px-6"
              >
                <CornerLeftUp className="size-3.5 shrink-0" />
                <span className="truncate">{tilde(file.path, home)}</span>
              </button>
              {file.note && (
                <p className="px-4 py-2 text-xs text-muted-foreground sm:px-6">
                  {file.note}
                </p>
              )}
              {file.text === undefined && !file.note && (
                <p className="px-4 py-2 text-xs text-muted-foreground sm:px-6">
                  Reading…
                </p>
              )}
              {file.text !== undefined && (
                <FileView path={file.path} text={file.text} />
              )}
            </div>
          )}
          <DirectoryTree
            inert={newFolder.open}
            root={base}
            dirs={dirs}
            onLoad={load}
            showHidden={showHidden}
            selected={chosen}
            onSelectDir={setPath}
            onSelectFile={browsing ? openFile : undefined}
            menu={ops.menu}
            className={cn(
              "min-h-0 flex-1 overflow-y-auto p-2 sm:px-4",
              file && "hidden",
            )}
          />
          {ops.dialogs}
    </>
  );
  if (inline)
    return (
      <div data-testid="files-pane" className="flex min-h-0 flex-1 flex-col" {...ops.dropTarget}>
        {body}
      </div>
    );
  return (
    <DialogPrimitive.Root open onOpenChange={(open) => !open && !newFolder.busy && onClose()}>
      <DialogPrimitive.Portal>
        <SheetOverlay />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          onEscapeKeyDown={(e) => {
            if (!newFolder.open) return;
            e.preventDefault();
            newFolder.cancel();
          }}
          {...ops.dropTarget}
          className="fixed inset-0 z-[60] flex flex-col bg-card shadow-2xl outline-none sm:left-auto sm:w-full sm:max-w-xl sm:border-l sm:border-border data-[state=open]:animate-[panel-in_200ms_ease-out]"
        >
          <div className="flex items-center justify-between gap-3 border-b border-border py-2 pl-4 pr-2">
            <DialogPrimitive.Title className="text-sm font-semibold">
              {title}
            </DialogPrimitive.Title>
            <Button
              variant="ghost"
              size="iconSm"
              aria-label="Close"
              disabled={newFolder.busy}
              onClick={onClose}
            >
              <X />
            </Button>
          </div>
          {body}
          {!newFolder.open && <div className="flex items-center justify-end gap-3 border-t border-border px-4 py-2.5 pb-[max(0.625rem,env(safe-area-inset-bottom))]">
            {browsing ? (
              <Button variant="outline" onClick={onClose}>
                Close
              </Button>
            ) : (
              <>
                <Button variant="outline" onClick={onClose}>
                  Cancel
                </Button>
                <Button aria-label="Use this folder"
                  variant="primary"
                  disabled={!isAbsolutePath(chosen)}
                  onClick={() => onChoose(chosen)}
                >
                  Choose
                </Button>
              </>
            )}
          </div>}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
