/** The boundary from the previous visit stays in place while the person catches up. */
export function LastSeen() {
  return (
    <div role="separator" aria-label="Last seen" className="my-6 flex items-center gap-3 text-xs text-muted-foreground">
      <span className="h-px min-w-0 flex-1 bg-border" />
      <span className="shrink-0">Last seen</span>
      <span className="h-px min-w-0 flex-1 bg-border" />
    </div>
  )
}
