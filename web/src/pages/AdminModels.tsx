import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { Table } from '@astryxdesign/core/Table'
import { Dialog, DialogHeader } from '@astryxdesign/core/Dialog'
import { TextInput } from '@astryxdesign/core/TextInput'
import { Selector } from '@astryxdesign/core/Selector'
import { MultiSelector } from '@astryxdesign/core/MultiSelector'
import { useToast } from '@astryxdesign/core/Toast'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type Model = { id: string; name?: string; family?: string; providers?: string[]; api_type?: string; url?: string; context_window?: number; max_tokens?: number }

export default function AdminModels() {
  const qc = useQueryClient()
  const showToast = useToast()
  const [isCreateOpen, setCreateOpen] = useState(false)
  const [deleteId, setDeleteId] = useState<string | null>(null)
  const [newId, setNewId] = useState('')
  const [newName, setNewName] = useState('')
  const [newFamily, setNewFamily] = useState('')
  const [newProviders, setNewProviders] = useState<string[]>([])
  const [newApiType, setNewApiType] = useState('')
  const [newUrl, setNewUrl] = useState('')
  const [newContext, setNewContext] = useState('')
  const [newMax, setNewMax] = useState('')
  const [error, setError] = useState<string | null>(null)

  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession })
  const csrf = csrfQuery.data?.csrf_token ?? null

  const models = useQuery({ queryKey: ['admin-models'], queryFn: () => apiFetch<{ models: Model[] }>('/api/admin/models') })
  const providersQuery = useQuery({ queryKey: ['admin-providers'], queryFn: () => apiFetch<{ providers: { id: string; name?: string; vendor?: string }[] }>('/api/admin/providers') })

  const createMut = useMutation({
    mutationFn: () =>
      apiFetch<void>('/api/admin/models', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({
          id: newId,
          name: newName || undefined,
          family: newFamily || undefined,
          providers: newProviders.length ? newProviders : undefined,
          api_type: newApiType || undefined,
          url: newUrl || undefined,
          context_window: newContext.trim() !== '' && !Number.isNaN(Number(newContext.trim())) ? Number(newContext.trim()) : undefined,
          max_tokens: newMax.trim() !== '' && !Number.isNaN(Number(newMax.trim())) ? Number(newMax.trim()) : undefined,
        }),
      }),
    onSuccess: () => {
      setNewId('')
      setCreateOpen(false)
      setError(null)
      showToast({ body: 'Model created.' })
      qc.invalidateQueries({ queryKey: ['admin-models'] })
      qc.invalidateQueries({ queryKey: ['models'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) =>
      apiFetch<void>(`/api/admin/models?id=${encodeURIComponent(id)}`, {
        method: 'DELETE',
        headers: { 'X-CSRF-Token': csrf ?? '' },
      }),
    onSuccess: () => {
      setDeleteId(null)
      setError(null)
      showToast({ body: 'Model deleted.' })
      qc.invalidateQueries({ queryKey: ['admin-models'] })
      qc.invalidateQueries({ queryKey: ['models'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const columns = [
    { key: 'id', header: 'Model ID', renderCell: (m: Model) => <Text type="body">{m.id}</Text> },
    { key: 'name', header: 'Name', renderCell: (m: Model) => <Text type="body">{m.name || '—'}</Text> },
    { key: 'api_type', header: 'API type', renderCell: (m: Model) => <Text type="body">{m.api_type || '—'}</Text> },
    { key: 'url', header: 'URL', renderCell: (m: Model) => <Text type="body">{m.url || '—'}</Text> },
    {
      key: 'actions',
      header: 'Actions',
      renderCell: (m: Model) => (
        <Button label="Delete" variant="ghost" size="sm" onClick={() => { setError(null); setDeleteId(m.id) }} />
      ),
    },
  ]

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>Models</Heading>
        <Button label="Add model" onClick={() => { setNewId(''); setNewName(''); setNewFamily(''); setNewProviders([]); setNewApiType(''); setNewUrl(''); setNewContext(''); setNewMax(''); setError(null); setCreateOpen(true) }} />
      </HStack>

      {error && <Text type="body" color="accent">{error}</Text>}

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Models</Heading>
          {models.isLoading && <Spinner />}
          {models.isError && (
            <Text type="body" color="accent">
              Failed to load models. <button onClick={() => models.refetch()}>Retry</button>
            </Text>
          )}
          {models.data && (models.data.models ?? []).length === 0 && (
            <Text type="body" color="secondary">No models.</Text>
          )}
          {models.data && (models.data.models ?? []).length > 0 && (
            <Table data={models.data.models} idKey="id" hasHover columns={columns} />
          )}
        </VStack>
      </Card>

      <Dialog isOpen={isCreateOpen} onOpenChange={setCreateOpen} purpose="form" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Add model" onOpenChange={setCreateOpen} />
          <TextInput label="Model ID" value={newId} onChange={setNewId} />
          <TextInput label="Name" value={newName} onChange={setNewName} />
          <TextInput label="Family" value={newFamily} onChange={setNewFamily} />
          <MultiSelector
            label="Providers"
            value={newProviders}
            onChange={setNewProviders}
            options={(providersQuery.data?.providers ?? []).map((p) => ({ value: p.id, label: p.name || p.id }))}
          />
          <Selector
            label="API type"
            value={newApiType || ''}
            onChange={(v) => { if (v !== null) setNewApiType(v) }}
            options={[
              { value: '', label: '(inherit)' },
              { value: 'chat-completions', label: 'chat-completions' },
              { value: 'messages', label: 'messages' },
              { value: 'responses', label: 'responses' },
              { value: 'systemone', label: 'systemone' },
              { value: 'embeddings', label: 'embeddings' },
              { value: 'moderations', label: 'moderations' },
            ]}
          />
          <TextInput label="URL (optional override)" value={newUrl} onChange={setNewUrl} />
          <TextInput label="Context window" value={newContext} onChange={setNewContext} />
          <TextInput label="Max tokens" value={newMax} onChange={setNewMax} />
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setCreateOpen(false)} />
            <Button label="Add" onClick={() => createMut.mutate()} isDisabled={!newId || createMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>

      <Dialog isOpen={deleteId !== null} onOpenChange={(open) => { if (!open) setDeleteId(null) }} purpose="required" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Delete model" onOpenChange={() => setDeleteId(null)} />
          <Text type="body">Delete model “{deleteId}”?</Text>
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setDeleteId(null)} />
            <Button label="Delete" onClick={() => deleteMut.mutate(deleteId!)} isDisabled={deleteMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>
    </VStack>
  )
}
