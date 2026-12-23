import { useRef, useState, type ReactNode } from "react";
import { Check, ChevronsUpDown, Plus, Search } from "lucide-react";
import { cn } from "../lib";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../ui/components/dropdown-menu";

// The form is a settings list: a label, its value, a hairline. A field only gets a box of its
// own when it is somewhere to write at length (the prompt).
export const plain =
  "w-full min-w-0 bg-transparent text-right text-[13px] outline-none placeholder:text-faint-foreground";

export function Row({
  label,
  hint,
  children,
}: {
  label: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="px-4 py-2">
      <div className="flex min-h-6 items-center gap-4 text-[13px]">
        <span className="flex max-w-[65%] shrink-0 items-center gap-2 text-muted-foreground">{label}</span>
        <div className="flex min-w-0 flex-1 justify-end">{children}</div>
      </div>
      {hint && (
        <p className="mt-0.5 text-left text-[11.5px] [overflow-wrap:anywhere] leading-4 text-faint-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/** Something a pick offers after its options, under a hairline, that makes a new choice: "New group…". */
export interface PickAction {
  label: string;
  onSelect: () => void;
}

/** The action's place in a native select. Never a value: choosing it leaves the choice as it was. */
const ACTION = ":action";

/** A native select with no box: the value, and a chevron to say it can be changed. */
export function Pick({
  label,
  value,
  onChange,
  options,
  action,
  disabled,
  danger,
  mono,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: [string, string][];
  action?: PickAction;
  disabled?: boolean;
  danger?: boolean;
  mono?: boolean;
}) {
  return (
    <span className="relative flex min-w-0 max-w-full items-center">
      <select
        aria-label={label}
        value={value}
        disabled={disabled}
        onChange={(e) => {
          if (e.target.value !== ACTION) return onChange(e.target.value);
          // The select is controlled: put the choice back before the action opens anything.
          e.target.value = value;
          action?.onSelect();
        }}
        className={cn(
          "min-w-0 max-w-full cursor-pointer appearance-none truncate bg-transparent py-0.5 pl-1 pr-5 text-right text-[13px] font-medium outline-none [text-align-last:right] disabled:cursor-not-allowed disabled:opacity-50",
          danger && "text-danger",
          mono && "font-mono text-xs font-normal",
        )}
      >
        {options.map(([id, text]) => (
          <option key={id} value={id}>
            {text}
          </option>
        ))}
        {action && (
          <>
            <hr />
            <option value={ACTION}>{action.label}</option>
          </>
        )}
      </select>
      <ChevronsUpDown className="pointer-events-none absolute right-0 size-3.5 text-faint-foreground" />
    </span>
  );
}

const FILTER_FROM = 8;

/** The options whose id or text holds every word of the query, keeping the chosen one. */
export function filterOptions(options: [string, string][], query: string, value: string): [string, string][] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return options;
  return options.filter(
    ([id, text]) => id === value || words.every((w) => id.toLowerCase().includes(w) || text.toLowerCase().includes(w)),
  );
}

/** A Pick whose list, once too long to scroll through, opens with a filter box at its top. */
export function FilterPick(props: Parameters<typeof Pick>[0]) {
  const { label, value, onChange, options, action, disabled, danger, mono } = props;
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  if (options.length <= FILTER_FROM) return <Pick {...props} />;
  const shown = filterOptions(options, query, value);
  const current = options.find(([id]) => id === value)?.[1] ?? value;
  const choose = (id: string) => {
    if (id !== value) onChange(id);
  };
  return (
    <DropdownMenu
      modal={false}
      open={open}
      onOpenChange={(open) => {
        setOpen(open);
        setQuery("");
        // A phone would throw its keyboard up over the list; wait for a tap in the box there.
        if (open && window.matchMedia?.("(pointer: fine)").matches) requestAnimationFrame(() => input.current?.focus());
      }}
    >
      <DropdownMenuTrigger
        aria-label={label}
        disabled={disabled}
        className={cn(
          "flex min-w-0 max-w-full cursor-pointer items-center gap-1 py-0.5 pl-1 text-right text-[13px] font-medium outline-none disabled:cursor-not-allowed disabled:opacity-50",
          danger && "text-danger",
          mono && "font-mono text-xs font-normal",
        )}
      >
        <span className="min-w-0 truncate">{current}</span>
        <ChevronsUpDown className="size-3.5 shrink-0 text-faint-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="flex max-h-80 w-72 max-w-[calc(100vw-2rem)] flex-col p-1">
        <div className="mb-1 flex shrink-0 items-center gap-1.5 rounded-lg border border-border px-2 py-1">
          <Search className="size-3.5 shrink-0 text-faint-foreground" />
          <input
            ref={input}
            type="search"
            aria-label={`Filter ${label.toLowerCase()}`}
            placeholder={`Filter ${options.length}`}
            spellCheck={false}
            autoCapitalize="off"
            className="w-full min-w-0 bg-transparent text-xs outline-none placeholder:text-faint-foreground"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              // Typing belongs to the box, not the menu's jump-to-letter; arrows and Escape still reach the menu.
              if (e.key === "Escape" || e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "Tab") return;
              e.stopPropagation();
              if (e.key === "Enter") {
                e.preventDefault();
                const first = shown.find(([id]) => id !== value || shown.length === 1);
                if (first) {
                  choose(first[0]);
                  setOpen(false);
                }
              }
            }}
          />
        </div>
        <div role="presentation" className="min-h-0 overflow-y-auto">
          {shown.map(([id, text]) => (
            <DropdownMenuItem
              key={id}
              onSelect={() => choose(id)}
              // Keep the pointer from pulling focus out of the filter box as it passes over rows.
              onPointerMove={(e) => e.preventDefault()}
              onPointerLeave={(e) => e.preventDefault()}
              className={cn(
                "rounded-md px-2 py-1.5 text-xs hover:bg-elevated",
                mono && "font-mono",
                id === value && "bg-accent-subtle",
              )}
            >
              <span className="min-w-0 flex-1 truncate">{text}</span>
              {id === value && <Check className="size-3.5" />}
            </DropdownMenuItem>
          ))}
          {shown.length === 1 && query && shown[0][0] === value && (
            <p className="px-2 py-1.5 text-xs text-muted-foreground">No other matches</p>
          )}
        </div>
        {action && (
          <>
            <DropdownMenuSeparator className="shrink-0" />
            <DropdownMenuItem onSelect={action.onSelect} className="shrink-0 rounded-md px-2 py-1.5 text-xs hover:bg-elevated">
              <Plus className="!size-3.5" />
              <span className="min-w-0 flex-1 truncate">{action.label}</span>
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
/** An on/off value for a settings row: the switch sits where a value would. */
export function Switch({
  label,
  on,
  onChange,
  disabled,
}: {
  label: string;
  on: boolean;
  onChange: (on: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-label={label}
      aria-checked={on}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={cn(
        "relative h-[18px] w-8 shrink-0 cursor-pointer rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-50",
        on ? "bg-accent" : "bg-border-strong",
      )}
    >
      <span
        className={cn(
          "absolute top-0.5 size-3.5 rounded-full bg-card transition-all",
          on ? "left-4" : "left-0.5",
        )}
      />
    </button>
  );
}
