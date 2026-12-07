import { useLayoutEffect, useState } from 'react'
import { Button } from '../ui/components/button'
import { Logo } from '../components/Logo'
import { login } from '../auth'
import { isDesktop } from '../desktop'
import { Feature } from '../features'

// Each provider button sends its Keycloak identity-provider hint.
//
// Every mark is the provider's own artwork, unaltered, from its brand kit, and the providers' rules
// set the button: Apple's logo must be black on white or white on black, Google's "G" must be on
// white inside a button edge, and GitHub's mark may only be black or white. So the buttons are
// white with Google's grey edge, and the page around them is light to match: sign-in has no dark
// theme, whatever this browser chose for the app.
//   Apple      developer.apple.com/design/resources ("Sign in with Apple" logo-only file)
//   Google     developers.google.com/identity/branding-guidelines (icon-only button)
//   GitHub     brand.github.com/foundations/logo (Invertocat)
//   Microsoft  learn.microsoft.com/entra/identity-platform/howto-add-branding-in-apps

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

// Apple's file is the whole button face: the padding around the logo is part of the artwork, so it
// is drawn at the button's full size. The square the file draws is the button, hence the view box.
function AppleIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="6 6 44 44" aria-hidden="true">
      <path fill="#000" d="M28.2226562,20.3846154 C29.0546875,20.3846154 30.0976562,19.8048315 30.71875,19.0317864 C31.28125,18.3312142 31.6914062,17.352829 31.6914062,16.3744437 C31.6914062,16.2415766 31.6796875,16.1087095 31.65625,16 C30.7304687,16.0362365 29.6171875,16.640178 28.9492187,17.4494596 C28.421875,18.06548 27.9414062,19.0317864 27.9414062,20.0222505 C27.9414062,20.1671964 27.9648438,20.3121424 27.9765625,20.3604577 C28.0351562,20.3725366 28.1289062,20.3846154 28.2226562,20.3846154 Z M25.2929688,35 C26.4296875,35 26.9335938,34.214876 28.3515625,34.214876 C29.7929688,34.214876 30.109375,34.9758423 31.375,34.9758423 C32.6171875,34.9758423 33.4492188,33.792117 34.234375,32.6325493 C35.1132812,31.3038779 35.4765625,29.9993643 35.5,29.9389701 C35.4179688,29.9148125 33.0390625,28.9122695 33.0390625,26.0979021 C33.0390625,23.6579784 34.9140625,22.5588048 35.0195312,22.474253 C33.7773438,20.6382708 31.890625,20.5899555 31.375,20.5899555 C29.9804688,20.5899555 28.84375,21.4596313 28.1289062,21.4596313 C27.3554688,21.4596313 26.3359375,20.6382708 25.1289062,20.6382708 C22.8320312,20.6382708 20.5,22.5950413 20.5,26.2911634 C20.5,28.5861411 21.3671875,31.013986 22.4335938,32.5842339 C23.3476562,33.9129053 24.1445312,35 25.2929688,35 Z" />
    </svg>
  )
}

// Google's current "G" is a gradient its SVG draws with HTML, so this is the centre of its
// pre-approved icon-only button image, cut inside the button's edge.
function GoogleIcon({ className }: { className?: string }) {
  return <img src="/brand/google-g.png" alt="" className={className} />
}

function GitHubIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 98 96" aria-hidden="true">
      <path fill="#000" d="M41.4395 69.3848C28.8066 67.8535 19.9062 58.7617 19.9062 46.9902C19.9062 42.2051 21.6289 37.0371 24.5 33.5918C23.2559 30.4336 23.4473 23.7344 24.8828 20.959C28.7109 20.4805 33.8789 22.4902 36.9414 25.2656C40.5781 24.1172 44.4062 23.543 49.0957 23.543C53.7852 23.543 57.6133 24.1172 61.0586 25.1699C64.0254 22.4902 69.2891 20.4805 73.1172 20.959C74.457 23.543 74.6484 30.2422 73.4043 33.4961C76.4668 37.1328 78.0937 42.0137 78.0937 46.9902C78.0937 58.7617 69.1934 67.6621 56.3691 69.2891C59.623 71.3945 61.8242 75.9883 61.8242 81.252L61.8242 91.2051C61.8242 94.0762 64.2168 95.7031 67.0879 94.5547C84.4102 87.9512 98 70.6289 98 49.1914C98 22.1074 75.9883 6.69539e-07 48.9043 4.309e-07C21.8203 1.92261e-07 -1.9479e-07 22.1074 -4.3343e-07 49.1914C-6.20631e-07 70.4375 13.4941 88.0469 31.6777 94.6504C34.2617 95.6074 36.75 93.8848 36.75 91.3008L36.75 83.6445C35.4102 84.2188 33.6875 84.6016 32.1562 84.6016C25.8398 84.6016 22.1074 81.1563 19.4277 74.7441C18.375 72.1602 17.2266 70.6289 15.0254 70.3418C13.877 70.2461 13.4941 69.7676 13.4941 69.1934C13.4941 68.0449 15.4082 67.1836 17.3223 67.1836C20.0977 67.1836 22.4902 68.9063 24.9785 72.4473C26.8926 75.2227 28.9023 76.4668 31.2949 76.4668C33.6875 76.4668 35.2187 75.6055 37.4199 73.4043C39.0469 71.7773 40.291 70.3418 41.4395 69.3848Z" />
    </svg>
  )
}

// Icon sizes are each kit's proportions in a 48px button: Google's 40px button scaled up, Apple's
// file edge to edge, and GitHub's and Microsoft's marks at half the button.
// In alphabetical order, the same as the iOS app and Keycloak's own sign-in page.
const providers = [
  { id: 'apple', name: 'Apple', icon: AppleIcon, iconClassName: '!size-12' },
  { id: 'github', name: 'GitHub', icon: GitHubIcon, iconClassName: '!size-6' },
  { id: 'google', name: 'Google', icon: GoogleIcon, iconClassName: 'size-9' },
  { id: 'microsoft', name: 'Microsoft', icon: MicrosoftIcon, iconClassName: '!size-6' },
]

export function LoginPage() {
  // The search and fragment come back too.
  const returnTo = location.pathname === '/auth/callback' ? '/' : location.pathname + location.search + location.hash
  // The desktop app signs in in the system browser and this window waits.
  const [waiting, setWaiting] = useState(false)
  // A sign-in is bound to this browser's key: when that cannot be read, it does not start.
  const [failed, setFailed] = useState(false)
  const start = (idp?: string) => {
    setFailed(false)
    if (isDesktop) setWaiting(true)
    void login(returnTo, idp).catch(() => {
      setWaiting(false)
      setFailed(true)
    })
  }
  // Light while this page is up: the theme is a class on <html>, put back for the app behind it.
  useLayoutEffect(() => {
    const root = document.documentElement
    if (!root.classList.contains('dark')) return
    root.classList.remove('dark')
    return () => root.classList.add('dark')
  }, [])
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
                className="size-12 overflow-hidden border-[#747775] bg-white px-0 hover:bg-white hover:opacity-85"
                title={`Sign in with ${provider.name}`}
                aria-label={`Sign in with ${provider.name}`}
                onClick={() => start(provider.id)}
              >
                <provider.icon className={provider.iconClassName} />
              </Button>
            ))}
          </div>
          <Feature flag="password_signin">
            {/* No provider hint, so Keycloak shows its own page with the password form. */}
            <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => start()}>
              Use a password
            </Button>
          </Feature>
          {waiting && <p className="text-sm text-muted-foreground">Finish signing in in your browser. This window carries on when you're done.</p>}
          {failed && <p role="alert" className="text-sm text-danger">Sign-in could not start. Reload and try again.</p>}
        </div>
      </main>
      <footer className="p-4 text-center text-sm text-muted-foreground">Built with questionable decisions and caffeine</footer>
    </div>
  )
}
