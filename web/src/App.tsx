import { Navigate, Route, Routes } from 'react-router-dom'
import { AppLayout } from './components/AppLayout'
import { SessionsPage } from './pages/SessionsPage'
import { MachinesPage } from './pages/MachinesPage'
import { MachinePage } from './pages/MachinePage'
import { SessionPage } from './pages/SessionPage'
import { GalleryPage } from './pages/GalleryPage'
import { UsagePage } from './pages/UsagePage'

export function App() {
  return (
    <AppLayout>
      <Routes>
        <Route path="/activity" element={<SessionsPage />} />
        {/* The view was called Sessions; old links still land on it. */}
        <Route path="/sessions" element={<Navigate to="/activity" replace />} />
        <Route path="/machines" element={<MachinesPage />} />
        <Route path="/machines/:hostId" element={<MachinePage />} />
        <Route path="/machines/:hostId/sessions/:sessionId" element={<SessionPage />} />
        <Route path="/usage" element={<UsagePage />} />
        <Route path="/gallery" element={<GalleryPage />} />
        <Route path="*" element={<Navigate to="/activity" replace />} />
      </Routes>
    </AppLayout>
  )
}
