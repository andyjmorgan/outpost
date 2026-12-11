import { LayoutGrid, Rows3 } from 'lucide-react'
import { Segment, Segmented } from '../ui/components/segmented'
import { setActivityView, type View } from '../session/activityLayout'

/** Rows or cards on Activity, from a tablet up; phones always show rows. As tall as the header's buttons (28px). */
export function ActivityView({ value }: { value: View }) {
  return (
    <Segmented aria-label="View" data-activity-view className="max-md:hidden">
      <Segment selected={value === 'rows'} aria-label="Rows" title="Rows" onClick={() => setActivityView('rows')} className="h-5.5 px-2 md:h-5.5 [&>svg]:size-3.5"><Rows3 aria-hidden="true" /></Segment>
      <Segment selected={value === 'cards'} aria-label="Cards" title="Cards" onClick={() => setActivityView('cards')} className="h-5.5 px-2 md:h-5.5 [&>svg]:size-3.5"><LayoutGrid aria-hidden="true" /></Segment>
    </Segmented>
  )
}
