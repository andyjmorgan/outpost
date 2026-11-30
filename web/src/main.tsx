import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { Toaster } from 'sonner'
import './index.css'
import { App } from './App'
import { LoginPage } from './pages/LoginPage'
import { initAuth } from './auth'

const root = createRoot(document.getElementById('root')!)

initAuth().then(
  ({ signedIn, returnTo }) => {
    // After the identity provider's redirect, put the address back to where the person was.
    if (returnTo) history.replaceState(null, '', returnTo)
    root.render(
      <StrictMode>
        {signedIn ? (
          <BrowserRouter>
            <App />
            <Toaster
              position="bottom-right"
              mobileOffset={{ bottom: 84 }}
              toastOptions={{ classNames: { toast: '!rounded-xl !border-border !bg-card !text-foreground !shadow-2xl', description: '!text-muted-foreground' } }}
            />
          </BrowserRouter>
        ) : (
          <LoginPage />
        )}
      </StrictMode>,
    )
  },
  (e) => {
    root.render(
      <div className="grid min-h-dvh place-items-center bg-background p-6 text-center text-sm text-muted-foreground">
        Outpost could not start: {String(e?.message ?? e)}. Reload to try again.
      </div>,
    )
  },
)
