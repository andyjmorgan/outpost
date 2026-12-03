import type { ReactNode } from 'react'

/** A section heading inside a long form: small and plain, so the controls are what is read. */
export function FormSection({ id, title, actions, children }: { id?: string; title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section id={id} className="scroll-mt-4 space-y-2">
      <div className="flex items-center justify-between gap-3">
        <h3 className="text-xs font-semibold text-muted-foreground">{title}</h3>
        {actions}
      </div>
      {children}
    </section>
  )
}
