import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { Table } from '@astryxdesign/core/Table'
import { apiFetch } from '../lib/api'

type Log = { method: string; path: string; status: number; duration_ms: number; at: string }

export default function AdminLogs() {
  const logs = useQuery({ queryKey: ['admin-logs'], queryFn: () => apiFetch<{ logs: Log[] }>('/api/admin/logs') })

  const columns = [
    { key: 'method', header: 'Method', renderCell: (l: Log) => <Text type="body">{l.method}</Text> },
    { key: 'path', header: 'Path', renderCell: (l: Log) => <Text type="body">{l.path}</Text> },
    { key: 'status', header: 'Status', renderCell: (l: Log) => <Text type="body">{l.status}</Text> },
    { key: 'duration_ms', header: 'Duration (ms)', renderCell: (l: Log) => <Text type="body">{l.duration_ms}</Text> },
  ]

  return (
    <VStack gap={6}>
      <Heading level={1}>Logs</Heading>
      <Card>
        <VStack gap={3}>
          <Heading level={2}>Recent requests</Heading>
          {logs.isLoading && <Spinner />}
          {logs.isError && (
            <Text type="body" color="accent">
              Failed to load logs. <button onClick={() => logs.refetch()}>Retry</button>
            </Text>
          )}
          {logs.data && (logs.data.logs ?? []).length === 0 && <Text type="body" color="secondary">No logs yet.</Text>}
          {logs.data && (logs.data.logs ?? []).length > 0 && (
            <Table data={(logs.data.logs ?? []).map((l, i) => ({ ...l, _key: `${l.at}-${i}` }))} idKey="_key" hasHover columns={columns} />
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
