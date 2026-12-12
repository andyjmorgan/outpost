import { GripVertical, Layers } from 'lucide-react'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { GROUP_BYS, setActivityGroupBy, type GroupBy } from '../session/activityLayout'

const LABEL: Record<GroupBy, string> = { status: 'Status', groups: 'Groups' }

/** Activity's Group button: by status or by the person's groups. Its label is the current choice. */
export function ActivityGroupBy({ value }: { value: GroupBy }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" data-activity-group-by aria-description={`Grouped by ${LABEL[value].toLowerCase()}`} title="Group">
          <Layers aria-hidden="true" />
          <span>{LABEL[value]}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuRadioGroup value={value} onValueChange={(v) => setActivityGroupBy(v as GroupBy)}>
          {GROUP_BYS.map((by) => <DropdownMenuRadioItem key={by} value={by}>{LABEL[by]}</DropdownMenuRadioItem>)}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** Arrange, on a phone in Groups: shows the grips that drag sessions and groups. Inverted while on. */
export function ActivityArrange({ on, onChange }: { on: boolean; onChange: (on: boolean) => void }) {
  return (
    <Button variant="outline" data-activity-arrange aria-pressed={on} aria-label="Arrange" title="Arrange" onClick={() => onChange(!on)}
      className={on ? 'border-foreground bg-foreground text-background hover:bg-foreground hover:text-background' : undefined}>
      <GripVertical aria-hidden="true" />
    </Button>
  )
}
