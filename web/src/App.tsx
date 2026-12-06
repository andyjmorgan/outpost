import { useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { TerminalPage } from './terminal/FloatingTerminals'
import { AppLayout } from './components/AppLayout'
import { AgentsPage } from './pages/AgentsPage'
import { SessionsPage } from './pages/SessionsPage'
import { NewSessionDialog } from './pages/NewSessionDialog'
import { MachinesPage } from './pages/MachinesPage'
import { MachinePage } from './pages/MachinePage'
import { SessionRoute } from './pages/SessionPage'
import { GalleryPage } from './pages/GalleryPage'
import { BackgroundTasksPreviewPage } from './pages/BackgroundTasksGallery'
import { PreferencesPage } from './pages/PreferencesPage'

export function App() {
  const [creating, setCreating] = useState(false)
  const newSession = () => setCreating(true)
  return (
    <AppLayout onNewSession={newSession}>
      <Routes>
        <Route path="/agents" element={<AgentsPage />} />
        <Route path="/agents/:hostId/:sessionId" element={<SessionRoute />} />
        <Route path="/activity" element={<SessionsPage onNewSession={newSession} />} />
        {/* The view was called Sessions; old links still land on it. */}
        <Route path="/sessions" element={<Navigate to="/activity" replace />} />
        <Route path="/machines" element={<MachinesPage />} />
        <Route path="/machines/:hostId" element={<MachinePage />} />
        <Route path="/machines/:hostId/sessions/:sessionId" element={<SessionRoute />} />
        <Route path="/usage" element={<Navigate to="/activity" replace />} />
        <Route path="/terminals/:hostId" element={<TerminalPage />} />
        <Route path="/gallery" element={<GalleryPage />} />
        <Route path="/gallery/background-tasks" element={<BackgroundTasksPreviewPage />} />
        <Route path="/preferences" element={<PreferencesPage />} />
        {/* The MCP service once sent approval links here; MCP access is now a Preferences setting. */}
        <Route path="/grant" element={<Navigate to="/preferences" replace />} />
        <Route path="*" element={<Navigate to="/activity" replace />} />
      </Routes>
      {creating && <NewSessionDialog onClose={() => setCreating(false)} />}
    </AppLayout>
  )
}
