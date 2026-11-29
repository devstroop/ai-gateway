import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { apiFetch } from '../lib/api'

export default function AdminUsage() {
  const usage = useQuery({ queryKey: ['admin-usage'], queryFn: () => apiFetch<{ usage: Record<string, number> }>('/api/admin/usage') })

  return (
    <VStack gap={6}>
      <Heading level={1}>Usage</Heading>
      <Card>
        <VStack gap={3}>
          <Heading level={2}>Counters</Heading>
          {usage.isLoading && <Spinner />}
          {usage.isError && (
            <Text type="body" color="accent">
              Failed to load usage. <button onClick={() => usage.refetch()}>Retry</button>
            </Text>
          )}
          {usage.data && (
            <VStack gap={2}>
              {Object.entries(usage.data.usage ?? {}).map(([k, v]) => (
                <Text key={k} type="body">{k}: {v}</Text>
              ))}
            </VStack>
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
