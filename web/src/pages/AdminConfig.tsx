import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { apiFetch } from '../lib/api'

type AdminConfigData = { default_model: string; timeout_ms: number; owned_by: string; providers?: unknown[] }

export default function AdminConfig() {
  const config = useQuery({ queryKey: ['admin-config'], queryFn: () => apiFetch<AdminConfigData>('/api/admin/config') })

  return (
    <VStack gap={6}>
      <Heading level={1}>Config</Heading>
      <Card>
        <VStack gap={3}>
          {config.isLoading && <Spinner />}
          {config.isError && (
            <Text type="body" color="accent">
              Failed to load config. <button onClick={() => config.refetch()}>Retry</button>
            </Text>
          )}
          {config.data && (
            <VStack gap={2}>
              <Text type="body">Default model: {config.data.default_model}</Text>
              <Text type="body">Timeout: {config.data.timeout_ms} ms</Text>
              <Text type="body">Owned by: {config.data.owned_by}</Text>
              <Text type="body">Providers: {config.data.providers?.length ?? 0}</Text>
            </VStack>
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
