import { useState } from 'react'
import { Button } from '../ui/components/button'
import { Logo } from '../components/Logo'
import { login } from '../auth'
import { isDesktop } from '../desktop'
import { cn } from '../lib'

// Each provider button sends its Keycloak identity-provider hint.

function MicrosoftIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 21 21" aria-hidden="true">
      <rect x="1" y="1" width="9" height="9" fill="#F25022" />
      <rect x="11" y="1" width="9" height="9" fill="#7FBA00" />
      <rect x="1" y="11" width="9" height="9" fill="#00A4EF" />
      <rect x="11" y="11" width="9" height="9" fill="#FFB900" />
    </svg>
  )
}

// Apple's rules for its button: only its own logo artwork (the logo-only file from Apple Design
// Resources), black on white in every theme, at the button's full size because the padding around
// the logo is part of the file. The square the file draws is the button, so the view box is that.
function AppleIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="6 6 44 44" aria-hidden="true">
      <path fill="#000" d="M28.2226562,20.3846154 C29.0546875,20.3846154 30.0976562,19.8048315 30.71875,19.0317864 C31.28125,18.3312142 31.6914062,17.352829 31.6914062,16.3744437 C31.6914062,16.2415766 31.6796875,16.1087095 31.65625,16 C30.7304687,16.0362365 29.6171875,16.640178 28.9492187,17.4494596 C28.421875,18.06548 27.9414062,19.0317864 27.9414062,20.0222505 C27.9414062,20.1671964 27.9648438,20.3121424 27.9765625,20.3604577 C28.0351562,20.3725366 28.1289062,20.3846154 28.2226562,20.3846154 Z M25.2929688,35 C26.4296875,35 26.9335938,34.214876 28.3515625,34.214876 C29.7929688,34.214876 30.109375,34.9758423 31.375,34.9758423 C32.6171875,34.9758423 33.4492188,33.792117 34.234375,32.6325493 C35.1132812,31.3038779 35.4765625,29.9993643 35.5,29.9389701 C35.4179688,29.9148125 33.0390625,28.9122695 33.0390625,26.0979021 C33.0390625,23.6579784 34.9140625,22.5588048 35.0195312,22.474253 C33.7773438,20.6382708 31.890625,20.5899555 31.375,20.5899555 C29.9804688,20.5899555 28.84375,21.4596313 28.1289062,21.4596313 C27.3554688,21.4596313 26.3359375,20.6382708 25.1289062,20.6382708 C22.8320312,20.6382708 20.5,22.5950413 20.5,26.2911634 C20.5,28.5861411 21.3671875,31.013986 22.4335938,32.5842339 C23.3476562,33.9129053 24.1445312,35 25.2929688,35 Z" />
    </svg>
  )
}

function GoogleIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 24 24" aria-hidden="true">
      <path d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92a5.06 5.06 0 0 1-2.2 3.32v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.1z" fill="#4285F4" />
      <path d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z" fill="#34A853" />
      <path d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z" fill="#FBBC05" />
      <path d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z" fill="#EA4335" />
    </svg>
  )
}

function GitHubIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <path d="M12 .7a11.5 11.5 0 0 0-3.64 22.4c.58.1.79-.25.79-.56v-2.23c-3.22.7-3.9-1.37-3.9-1.37-.52-1.34-1.28-1.69-1.28-1.69-1.05-.72.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.77 2.7 1.26 3.36.96.1-.75.4-1.26.73-1.55-2.57-.29-5.27-1.28-5.27-5.68 0-1.26.45-2.28 1.19-3.09-.12-.29-.52-1.47.11-3.05 0 0 .97-.31 3.16 1.18a10.9 10.9 0 0 1 5.76 0c2.19-1.49 3.16-1.18 3.16-1.18.63 1.58.23 2.76.11 3.05.74.81 1.19 1.83 1.19 3.09 0 4.41-2.71 5.38-5.29 5.67.42.36.79 1.06.79 2.14v3.18c0 .31.21.67.8.56A11.5 11.5 0 0 0 12 .7Z" />
    </svg>
  )
}

const providers = [
  { id: 'google', name: 'Google', icon: GoogleIcon },
  { id: 'github', name: 'GitHub', icon: GitHubIcon },
  { id: 'microsoft', name: 'Microsoft', icon: MicrosoftIcon },
  { id: 'apple', name: 'Apple', icon: AppleIcon, buttonClassName: 'overflow-hidden bg-white hover:bg-white hover:opacity-85', iconClassName: '!size-12' },
]

export function LoginPage() {
  // The search and fragment come back too.
  const returnTo = location.pathname === '/auth/callback' ? '/' : location.pathname + location.search + location.hash
  // The desktop app signs in in the system browser and this window waits.
  const [waiting, setWaiting] = useState(false)
  const start = (idp: string) => {
    if (isDesktop) setWaiting(true)
    void login(returnTo, idp).catch(() => setWaiting(false))
  }
  return (
    <div className="flex min-h-dvh flex-col bg-background text-foreground">
      <main className="flex flex-1 items-center justify-center p-4">
        <div className="w-full max-w-sm space-y-6 text-center">
          <div className="flex flex-col items-center space-y-4">
            <Logo compact imageClassName="size-24" />
            <div className="space-y-2">
              <h1 className="text-3xl font-semibold">Welcome back</h1>
              <p className="text-muted-foreground">Sign in to connect to your agents</p>
            </div>
          </div>
          <div className="flex justify-center gap-4">
            {providers.map((provider) => (
              <Button
                key={provider.id}
                variant="outline"
                className={cn('size-12 px-0', provider.buttonClassName)}
                title={`Sign in with ${provider.name}`}
                aria-label={`Sign in with ${provider.name}`}
                onClick={() => start(provider.id)}
              >
                <provider.icon className={provider.iconClassName ?? '!size-6'} />
              </Button>
            ))}
          </div>
          {waiting && <p className="text-sm text-muted-foreground">Finish signing in in your browser. This window carries on when you're done.</p>}
        </div>
      </main>
      <footer className="p-4 text-center text-sm text-muted-foreground">Built with questionable decisions and caffeine</footer>
    </div>
  )
}
