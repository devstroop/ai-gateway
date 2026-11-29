import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { Table } from '@astryxdesign/core/Table'
import { apiFetch } from '../lib/api'

type Session = { id: string; username: string; expires_at: string }

export default function AdminSessions() {
  const sessions = useQuery({
    queryKey: ['admin-sessions'],
    queryFn: () => apiFetch<{ sessions: Session[] }>('/api/admin/sessions'),
  })

  const columns = [
    { key: 'username', header: 'User', renderCell: (s: Session) => <Text type="body">{s.username}</Text> },
    { key: 'id', header: 'Session ID', renderCell: (s: Session) => <Text type="body">{s.id.slice(0, 12)}…</Text> },
    { key: 'expires_at', header: 'Expires', renderCell: (s: Session) => <Text type="body">{new Date(s.expires_at).toLocaleString()}</Text> },
  ]

  return (
    <VStack gap={6}>
      <Heading level={1}>Sessions</Heading>
      <Card>
        <VStack gap={3}>
          <Heading level={2}>Active sessions</Heading>
          {sessions.isLoading && <Spinner />}
          {sessions.isError && (
            <Text type="body" color="accent">
              Failed to load sessions. <button onClick={() => sessions.refetch()}>Retry</button>
            </Text>
          )}
          {sessions.data && (sessions.data.sessions ?? []).length === 0 && (
            <Text type="body" color="secondary">No active sessions.</Text>
          )}
          {sessions.data && (sessions.data.sessions ?? []).length > 0 && (
            <Table data={sessions.data.sessions} idKey="id" hasHover columns={columns} />
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
