// Sign-in for browser fixtures: none. Calls go to whatever the test's page routes answer.
export const hasSession = () => true
export const api = (path: string, init: RequestInit = {}) => fetch(path, init)
export const accountSubject = () => 'fixture'
