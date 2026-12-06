import { useState, type ReactNode } from "react";
import { ChevronsUpDown, Search } from "lucide-react";
import { cn } from "../lib";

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

/** A native select with no box: the value, and a chevron to say it can be changed. */
export function Pick({
  label,
  value,
  onChange,
  options,
  disabled,
  danger,
  mono,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: [string, string][];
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
        onChange={(e) => onChange(e.target.value)}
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

/** A Pick that grows a filter box once its list is too long to scroll through. */
export function FilterPick(props: Parameters<typeof Pick>[0]) {
  const [query, setQuery] = useState("");
  if (props.options.length <= FILTER_FROM) return <Pick {...props} />;
  const shown = filterOptions(props.options, query, props.value);
  return (
    <span className="flex min-w-0 max-w-full items-center gap-2">
      <span className="flex w-28 shrink-0 items-center gap-1 rounded-md border border-border px-1.5 py-0.5">
        <Search className="size-3 shrink-0 text-faint-foreground" />
        <input
          type="search"
          aria-label={`Filter ${props.label.toLowerCase()}`}
          placeholder={`Filter ${props.options.length}`}
          spellCheck={false}
          autoCapitalize="off"
          className="w-full min-w-0 bg-transparent text-xs outline-none placeholder:text-faint-foreground"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") e.preventDefault();
            if (e.key === "Escape" && query) {
              e.preventDefault();
              e.stopPropagation();
              setQuery("");
            }
          }}
        />
      </span>
      <Pick {...props} options={shown} />
    </span>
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
