import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { CircleAlert, CircleCheck, X } from 'lucide-react'
import { Toaster } from 'sonner'
import './index.css'
import { App } from './App'
import { LoginPage } from './pages/LoginPage'
import { initAuth } from './auth'
import { watchForUpdates } from './staleBuild'
import { startPresence } from './outpost/presence'
import { keepStorage } from './outpost/keystore'
import { atComputer, startDesktopNotices } from './session/desktopNotice'
import { openLinksOutside } from './desktop'

watchForUpdates()
openLinksOutside()

const root = createRoot(document.getElementById('root')!)

initAuth().then(
  ({ signedIn, returnTo }) => {
    // After the identity provider's redirect, put the address back to where the person was.
    if (returnTo) history.replaceState(null, '', returnTo)
    // Phone alerts are held back only while someone is using an app, so say when this one is.
    if (signedIn) {
      startPresence(atComputer)
      startDesktopNotices()
      keepStorage()
    }
    root.render(
      <StrictMode>
        {signedIn ? (
          <BrowserRouter>
            <App />
            <Toaster
              // At the top: the newest message is at the bottom of a conversation, and a toast
              // must not sit on it or on the composer. Below the needs-you strip while it shows.
              // Dismiss puts it away without opening it. The control is drawn in the row, not as
              // Sonner's round badge in the corner (index.css).
              position="top-center"
              closeButton
              offset={{ top: 'var(--toast-top, 52px)' }}
              mobileOffset={{ top: 'var(--toast-top, 52px)' }}
              icons={{ success: <CircleCheck className="size-4 text-success" />, error: <CircleAlert className="size-4 text-danger" />, close: <X className="size-3.5" /> }}
              toastOptions={{
                closeButtonAriaLabel: 'Dismiss',
                classNames: {
                  toast: '!rounded-lg !border-border !bg-card !py-2.5 !text-[13px] !text-foreground !shadow-2xl',
                  description: '!text-muted-foreground',
                  closeButton: '!static !inset-auto !order-1 !ml-auto !size-6 !shrink-0 !transform-none !rounded-lg !border-transparent !bg-transparent !p-0 !text-muted-foreground !shadow-none hover:!border-transparent hover:!bg-elevated hover:!text-foreground',
                },
              }}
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
