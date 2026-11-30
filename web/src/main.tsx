import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { Toaster } from 'sonner'
import './index.css'
import { App } from './App'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <App />
      <Toaster
        position="bottom-right"
        toastOptions={{ classNames: { toast: '!rounded-xl !border-border !bg-card !text-foreground !shadow-2xl', description: '!text-muted-foreground' } }}
      />
    </BrowserRouter>
  </StrictMode>,
)
