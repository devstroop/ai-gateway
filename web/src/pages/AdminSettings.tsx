import { useState, useEffect } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Selector } from '@astryxdesign/core/Selector'
import { useToast } from '@astryxdesign/core/Toast'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

export default function AdminSettings() {
  const qc = useQueryClient()
  const showToast = useToast()
  const [defaultModel, setDefaultModel] = useState('')
  const [dirty, setDirty] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const runtime = useQuery({
    queryKey: ['runtime'],
    queryFn: () => apiFetch<{ default_model: string; found: boolean }>('/api/admin/runtime'),
  })
  const models = useQuery({
    queryKey: ['models'],
    queryFn: () => apiFetch<{ data: { id: string }[] }>('/v1/models'),
  })

  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession })
  const csrf = csrfQuery.data?.csrf_token ?? null

  useEffect(() => {
    if (runtime.data && !dirty) setDefaultModel(runtime.data.default_model ?? '')
  }, [runtime.data, dirty])

  const saveMut = useMutation({
    mutationFn: async (value: string) => {
      await apiFetch<void>('/api/admin/runtime', {
        method: 'PUT',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({ default_model: value }),
      })
      return value
    },
    onSuccess: (value) => {
      setDefaultModel(value)
      setDirty(false)
      setError(null)
      showToast({ body: 'Runtime settings saved.' })
      qc.invalidateQueries({ queryKey: ['runtime'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const clearMut = useMutation({
    mutationFn: () =>
      apiFetch<void>('/api/admin/runtime', {
        method: 'PUT',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({ default_model: '' }),
      }),
    onSuccess: () => {
      setDefaultModel('')
      setDirty(false)
      setError(null)
      showToast({ body: 'Runtime settings cleared.' })
      qc.invalidateQueries({ queryKey: ['runtime'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  return (
    <VStack gap={6}>
      <Heading level={1}>Settings</Heading>

      {error && <Text type="body" color="accent">{error}</Text>}

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Runtime settings</Heading>
          <Selector
            label="Default model"
            value={defaultModel || null}
            hasClear
            onChange={(v) => { setDefaultModel(v ?? ''); setDirty(true) }}
            options={(models.data?.data ?? []).map((m) => ({ value: m.id, label: m.id }))}
            placeholder="Select a model"
          />
          <HStack gap={3}>
            <Button label="Save" onClick={() => saveMut.mutate(defaultModel)} isDisabled={!dirty || saveMut.isPending || !csrf} />
            <Button label="Clear" variant="secondary" onClick={() => clearMut.mutate()} isDisabled={clearMut.isPending || !csrf} />
          </HStack>
          {runtime.data?.found === false && (
            <Text type="body" color="secondary">Not set (using config default).</Text>
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
