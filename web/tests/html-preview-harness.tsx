// The page tests/html-preview.mjs drives: the real HtmlPreview, in a page that keeps a secret
// where the client keeps its own (localStorage), showing whatever HTML the test hands it.
import { createRoot } from 'react-dom/client'
import '../src/index.css'
import { HtmlPreview } from '../src/session/HtmlPreview'

localStorage.setItem('oidc.user:secret', 'the-token')
const root = createRoot(document.getElementById('root')!)
;(window as unknown as { show: (html: string) => void }).show = (html) => root.render(<HtmlPreview html={html} title="Preview" />)
