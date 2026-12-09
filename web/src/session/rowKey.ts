/**
 * One session on one machine, as `host/session`. Pins and flags are kept in this browser under
 * it (sessionMarks.ts), so its form must not change.
 */
export const rowKey = (row: { hostId: string; session: { id: string } }) => row.hostId + '/' + row.session.id
