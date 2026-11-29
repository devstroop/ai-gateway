import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { Table } from '@astryxdesign/core/Table'
import { apiFetch } from '../lib/api'

type Audit = { at: string; actor: string; action: string; target: string }

export default function AdminAudit() {
  const audit = useQuery({ queryKey: ['admin-audit'], queryFn: () => apiFetch<{ audit: Audit[] }>('/api/admin/audit') })

  const columns = [
    { key: 'at', header: 'Time', renderCell: (a: Audit) => <Text type="body">{new Date(a.at).toLocaleString()}</Text> },
    { key: 'actor', header: 'Actor', renderCell: (a: Audit) => <Text type="body">{a.actor}</Text> },
    { key: 'action', header: 'Action', renderCell: (a: Audit) => <Text type="body">{a.action}</Text> },
    { key: 'target', header: 'Target', renderCell: (a: Audit) => <Text type="body">{a.target}</Text> },
  ]

  return (
    <VStack gap={6}>
      <Heading level={1}>Audit</Heading>
      <Card>
        <VStack gap={3}>
          <Heading level={2}>Recent events</Heading>
          {audit.isLoading && <Spinner />}
          {audit.isError && (
            <Text type="body" color="accent">
              Failed to load audit. <button onClick={() => audit.refetch()}>Retry</button>
            </Text>
          )}
          {audit.data && (audit.data.audit ?? []).length === 0 && <Text type="body" color="secondary">No audit events.</Text>}
          {audit.data && (audit.data.audit ?? []).length > 0 && (
            <Table data={(audit.data.audit ?? []).map((a, i) => ({ ...a, _key: `${a.at}-${i}` }))} idKey="_key" hasHover columns={columns} />
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
