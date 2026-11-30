import { useCallback, useRef, useState } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { CornerLeftUp, Eye, EyeOff, Home, RefreshCw, X } from "lucide-react";
import { Button } from "../ui/components/button";
import { Input } from "../ui/components/input";
import { DirectoryTree } from "../fabric/DirectoryTree";
import { parentPath, type DirEntry, type DirNode } from "../fabric/host";
import type { HostConnection } from "../outpost/connection";
import { cn } from "../lib";

// Choosing a folder on a machine. It takes the whole screen on a phone and slides in from the
// right on a desktop, because a folder tree needs room. The tree itself is Fabric's.

/** The machine's folders as the tree reads them: one listing per folder, cached, again on force. */
export function useHostFs(conn: HostConnection | undefined) {
  const [dirs, setDirs] = useState<Record<string, DirNode>>({});
  const asked = useRef(new Set<string>());
  const owner = useRef(conn);
  if (owner.current !== conn) {
    // Another machine: its tree never shows the last one's folders.
    owner.current = conn;
    asked.current = new Set();
    if (Object.keys(dirs).length) setDirs({});
  }
  const load = useCallback(
    (path: string, force?: boolean) => {
      if (!conn || (!force && asked.current.has(path))) return;
      asked.current.add(path);
      const put = (update: (prev: DirNode | undefined) => DirNode) =>
        setDirs((all) => ({ ...all, [path]: update(all[path]) }));
      put((prev) => ({ ...prev, loading: true }));
      conn
        .call<{ entries: { name: string; isDir: boolean }[] }>("files.list", {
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
            asked.current.delete(path);
            put((prev) => ({
              loading: false,
              entries: prev?.entries,
              error: error.message,
            }));
          },
        );
    },
    [conn],
  );
  return { dirs, load };
}

const tilde = (path: string, home: string) =>
  home && (path === home || path.startsWith(home + "/"))
    ? "~" + path.slice(home.length)
    : path;

export function FolderPanel({
  conn,
  home,
  initial,
  recent,
  onClose,
  onChoose,
  title = "Choose a folder",
}: {
  conn: HostConnection;
  home: string;
  initial: string;
  recent: string[];
  onClose: () => void;
  /** Left out, the panel is a browser: files open to be read and nothing is chosen. */
  onChoose?: (path: string) => void;
  title?: string;
}) {
  const browsing = !onChoose;
  const [file, setFile] = useState<{
    path: string;
    text?: string;
    note?: string;
  } | null>(null);
  const openFile = (path: string) => {
    setFile({ path });
    conn
      .call<{
        content: string;
        exists: boolean;
        size: number;
        truncated: boolean;
      }>("files.read", { path, allowOutsideHome: true, maxBytes: 262144 })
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
  const { dirs, load } = useHostFs(conn);
  const [path, setPath] = useState(initial);
  // Where the tree is rooted: the home folder, or a parent of it after "Up".
  const [base, setBase] = useState(() =>
    home && (initial === home || initial.startsWith(home + "/"))
      ? home
      : parentPath(initial),
  );
  const [showHidden, setShowHidden] = useState(false);
  const chosen = path.trim();
  const parent = parentPath(base);
  const jump = (to: string) => {
    setPath(to);
    if (!(to === base || to.startsWith(base.replace(/\/+$/, "") + "/")))
      setBase(to);
  };
  const tool =
    "grid size-9 shrink-0 cursor-pointer place-items-center rounded-lg text-muted-foreground transition-colors hover:bg-elevated hover:text-foreground disabled:cursor-default disabled:opacity-40";
  return (
    <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-[60] bg-black/60 data-[state=open]:animate-[overlay-in_150ms_ease-out]" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          className="fixed inset-0 z-[60] flex flex-col bg-card shadow-2xl outline-none sm:left-auto sm:w-full sm:max-w-xl sm:border-l sm:border-border data-[state=open]:animate-[panel-in_200ms_ease-out]"
        >
          <div className="flex items-center justify-between gap-3 border-b border-border px-4 py-3 sm:px-6">
            <DialogPrimitive.Title className="text-lg font-semibold tracking-tight">
              {title}
            </DialogPrimitive.Title>
            <Button
              variant="ghost"
              size="icon"
              aria-label="Close"
              onClick={onClose}
            >
              <X className="size-5" />
            </Button>
          </div>
          <div className="space-y-3 border-b border-border px-4 py-3 sm:px-6">
            <div className="flex items-center gap-2">
              <Input
                aria-label="Folder path"
                className="font-mono text-xs"
                spellCheck={false}
                autoCapitalize="off"
                autoCorrect="off"
                value={path}
                onChange={(e) => jump(e.target.value)}
              />
              <Button
                variant="outline"
                size="icon"
                className="size-10 shrink-0"
                aria-label="Home folder"
                title="Home folder"
                onClick={() => (setBase(home || "/"), setPath(home || "/"))}
              >
                <Home />
              </Button>
            </div>
            {recent.length > 0 && (
              <div
                className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-0.5"
                aria-label="Recent folders"
              >
                {recent.map((dir) => (
                  <button
                    key={dir}
                    type="button"
                    title={dir}
                    onClick={() => jump(dir)}
                    className={cn(
                      "shrink-0 cursor-pointer rounded-md px-2 py-1.5 font-mono text-[11px] transition-colors",
                      dir === chosen
                        ? "bg-accent/15 text-foreground"
                        : "bg-elevated text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {tilde(dir, home)}
                  </button>
                ))}
              </div>
            )}
          </div>
          <div className="flex items-center gap-1 border-b border-border bg-elevated/60 px-2 py-1 sm:px-4">
            <button
              type="button"
              aria-label="Up one folder"
              title={parent === base ? "At the top" : `Up to ${parent}`}
              disabled={parent === base}
              onClick={() => (setBase(parent), setPath(parent))}
              className={tool}
            >
              <CornerLeftUp className="size-4" />
            </button>
            <button
              type="button"
              role="treeitem"
              aria-selected={chosen === base}
              title={`Choose ${base}`}
              onClick={() => setPath(base)}
              className={cn(
                "min-w-0 cursor-pointer truncate rounded-md px-2 py-1.5 font-mono text-xs transition-colors",
                chosen === base
                  ? "bg-accent/15 text-foreground"
                  : "text-muted-foreground hover:bg-elevated hover:text-foreground",
              )}
            >
              {tilde(base, home)}
            </button>
            <button
              type="button"
              role="switch"
              aria-checked={showHidden}
              aria-label="Show hidden entries"
              title="Show hidden entries"
              onClick={() => setShowHidden((v) => !v)}
              className={cn(
                tool,
                "ml-auto",
                showHidden && "bg-accent/15 text-accent",
              )}
            >
              {showHidden ? (
                <Eye className="size-4" />
              ) : (
                <EyeOff className="size-4" />
              )}
            </button>
            <button
              type="button"
              aria-label="Refresh"
              title="Read the folder again"
              onClick={() => load(chosen || base, true)}
              className={tool}
            >
              <RefreshCw className="size-4" />
            </button>
          </div>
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
                <pre
                  data-testid="file-preview"
                  className="min-h-0 flex-1 overflow-auto bg-code p-4 font-mono text-xs leading-5 text-code-foreground sm:px-6"
                >
                  {file.text || "(empty)"}
                </pre>
              )}
            </div>
          )}
          <DirectoryTree
            root={base}
            dirs={dirs}
            onLoad={load}
            showHidden={showHidden}
            selected={chosen}
            onSelectDir={setPath}
            onSelectFile={browsing ? openFile : undefined}
            className={cn(
              "min-h-0 flex-1 overflow-y-auto p-2 sm:px-4",
              file && "hidden",
            )}
          />
          <div className="flex items-center gap-3 border-t border-border px-4 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:px-6">
            <p
              className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground"
              title={chosen}
            >
              {tilde(chosen, home) || "—"}
            </p>
            {browsing ? (
              <Button variant="outline" onClick={onClose}>
                Close
              </Button>
            ) : (
              <>
                <Button variant="outline" onClick={onClose}>
                  Cancel
                </Button>
                <Button
                  variant="primary"
                  disabled={!chosen.startsWith("/")}
                  onClick={() => onChoose(chosen)}
                >
                  Use this folder
                </Button>
              </>
            )}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
