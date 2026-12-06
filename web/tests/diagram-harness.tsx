// The page tests/diagrams.mjs drives: the real Diagram component, with the app's stylesheet, and
// nothing else. window.show(source) draws one diagram in place of the last; window.clean is the
// sanitiser on its own.
import { createRoot } from 'react-dom/client'
import '../src/index.css'
import { Diagram } from '../src/session/Diagram'
import { cleanSvg } from '../src/session/diagramGuard'

const root = createRoot(document.getElementById('root')!)
let n = 0
;(window as unknown as { show: (source: string) => void }).show = (source) => root.render(<Diagram key={n++} source={source} />)
;(window as unknown as { clean: typeof cleanSvg }).clean = cleanSvg
