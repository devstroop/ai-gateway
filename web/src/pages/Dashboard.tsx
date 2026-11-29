import { useQuery } from '@tanstack/react-query'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Heading } from '@astryxdesign/core/Heading'
import { Badge } from '@astryxdesign/core/Badge'
import { HStack } from '@astryxdesign/core/HStack'
import { VStack } from '@astryxdesign/core/VStack'
import { Grid } from '@astryxdesign/core/Grid'
import { Text } from '@astryxdesign/core/Text'
import { Table } from '@astryxdesign/core/Table'
import { apiFetch } from '../lib/api'

type Model = { id: string; object: string; owned_by: string }

export default function Dashboard() {
  const health = useQuery({
    queryKey: ['health'],
    queryFn: () => apiFetch<{ status: string }>('/health'),
  })
  const models = useQuery({
    queryKey: ['models'],
    queryFn: () => apiFetch<{ object: string; data: Model[] }>('/v1/models'),
  })

  const columns = [
    { key: 'id', header: 'Model', renderCell: (m: Model) => <Text type="body">{m.id}</Text> },
    { key: 'owned_by', header: 'Owner', renderCell: (m: Model) => <Badge variant="neutral" label={m.owned_by} /> },
  ]

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>Dashboard</Heading>
        <Badge
          variant={health.data?.status === 'ok' ? 'success' : 'neutral'}
          label={health.isLoading ? 'checking…' : health.data?.status ?? 'unknown'}
        />
      </HStack>

      <Grid columns={{ minWidth: 240, max: 4 }} gap={4}>
        <Card>
          <VStack gap={2}>
            <Text type="supporting" color="secondary">Health</Text>
            <Heading level={2}>{health.data?.status ?? '—'}</Heading>
          </VStack>
        </Card>
        <Card>
          <VStack gap={2}>
            <Text type="supporting" color="secondary">Models</Text>
            <Heading level={2}>{models.data?.data.length ?? 0}</Heading>
          </VStack>
        </Card>
      </Grid>

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Available models</Heading>
          {models.isLoading && <Text type="body">Loading…</Text>}
          {models.isError && <Text type="body" color="accent">Failed: {(models.error as Error).message}</Text>}
          {models.data && models.data.data.length === 0 && (
            <Text type="body" color="secondary">No models advertised.</Text>
          )}
          {models.data && models.data.data.length > 0 && (
            <Table data={models.data.data} columns={columns} idKey="id" hasHover />
          )}
        </VStack>
      </Card>

      <HStack gap={3}>
        <Button label="Refresh health" onClick={() => health.refetch()} />
        <Button label="Refresh models" variant="secondary" onClick={() => models.refetch()} />
      </HStack>
    </VStack>
  )
}
