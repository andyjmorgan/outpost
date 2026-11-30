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
function takePairingFromUrl(): Pairing | null {
  const pairing = parsePairing(location.hash)
  if (location.hash.startsWith('#pair=')) history.replaceState(null, '', location.pathname + location.search)
  return pairing
}

export function App() {
  const [pairing, setPairing] = useState<Pairing | null>(takePairingFromUrl)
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
