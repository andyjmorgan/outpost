import type { ReactNode } from "react";
import { ChevronsUpDown } from "lucide-react";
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
  label: string;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="px-4 py-2">
      <div className="flex min-h-6 items-center gap-4 text-[13px]">
        <span className="shrink-0 text-muted-foreground">{label}</span>
        <div className="flex min-w-0 flex-1 justify-end">{children}</div>
      </div>
      {hint && (
        <p className="mt-0.5 break-all text-right text-[11.5px] leading-4 text-faint-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/** A native select with no box: the value, and a chevron to say it can be changed. */
export function Pick({
  label,
  describedBy,
  value,
  onChange,
  options,
  disabled,
  danger,
  mono,
}: {
  label: string;
  describedBy?: string;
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
        aria-describedby={describedBy}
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
