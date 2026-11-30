import { useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { AppLayout } from './components/AppLayout'
import { PairDialog } from './pages/PairDialog'
import { MachinesPage } from './pages/MachinesPage'
import { MachinePage } from './pages/MachinePage'
import { SessionPage } from './pages/SessionPage'
import { parsePairing, type Pairing } from './outpost/hosts'

// A pairing link carries the host key and a single-use token in its fragment. Take them out of
// the address bar and the history before anything else can see them.
//
// Signing in is a round trip to the identity provider, so a pairing that arrives before
// sign-in waits in this tab's session storage and is picked up afterwards.
const PENDING = 'outpost-pending-pair'

export function takePairingFromUrl() {
  if (!location.hash.startsWith('#pair=')) return
  const hash = location.hash
  history.replaceState(null, '', location.pathname + location.search)
  if (parsePairing(hash)) sessionStorage.setItem(PENDING, hash)
}

function pendingPairing(): Pairing | null {
  return parsePairing(sessionStorage.getItem(PENDING) ?? '')
}

export function App() {
  const [pairing, setPairingState] = useState<Pairing | null>(pendingPairing)
  const setPairing = (p: Pairing | null) => {
    // Once shown or dismissed it is not kept: the token is single-use anyway.
    sessionStorage.removeItem(PENDING)
    setPairingState(p)
  }
  return (
    <AppLayout>
      <Routes>
        <Route path="/machines" element={<MachinesPage onPair={setPairing} />} />
        <Route path="/machines/:hostId" element={<MachinePage />} />
        <Route path="/machines/:hostId/sessions/:sessionId" element={<SessionPage />} />
        <Route path="*" element={<Navigate to="/machines" replace />} />
      </Routes>
      <PairDialog pairing={pairing} onClose={() => setPairing(null)} />
    </AppLayout>
  )
}
