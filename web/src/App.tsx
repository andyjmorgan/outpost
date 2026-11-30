import { Navigate, Route, Routes } from 'react-router-dom'
import { AppLayout } from './components/AppLayout'
import { MachinesPage } from './pages/MachinesPage'
import { MachinePage } from './pages/MachinePage'
import { SessionPage } from './pages/SessionPage'

export function App() {
  return (
    <AppLayout>
      <Routes>
        <Route path="/machines" element={<MachinesPage />} />
        <Route path="/machines/:hostId" element={<MachinePage />} />
        <Route path="/machines/:hostId/sessions/:sessionId" element={<SessionPage />} />
        <Route path="*" element={<Navigate to="/machines" replace />} />
      </Routes>
    </AppLayout>
  )
}
