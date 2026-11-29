import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Collapsible } from '@astryxdesign/core/Collapsible'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Spinner } from '@astryxdesign/core/Spinner'
import { Table } from '@astryxdesign/core/Table'
import { Dialog, DialogHeader } from '@astryxdesign/core/Dialog'
import { TextInput } from '@astryxdesign/core/TextInput'
import { TextArea } from '@astryxdesign/core/TextArea'
import { PasswordInput } from '../components/PasswordInput'
import { Selector } from '@astryxdesign/core/Selector'
import { useToast } from '@astryxdesign/core/Toast'
import { CloudArrowDownIcon } from '@heroicons/react/24/outline'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type Provider = { id: string; name?: string; vendor: string; api_type: string; models: any[]; url: string; proxy?: string; has_authorization?: boolean }

const emptyForm = { id: '', vendor: 'reflection', api_type: 'chat-completions', url: '', proxy: '', authorization: '', models: '[\n  "*"\n]' }

function parseModels(raw: string): any[] | null {
  const trimmed = raw.trim()
  if (!trimmed) return []
  try {
    const parsed = JSON.parse(trimmed)
    if (Array.isArray(parsed)) return parsed
  } catch {
    return null
  }
  return null
}

export default function AdminProviders() {
  const qc = useQueryClient()
  const showToast = useToast()
  const [isCreateOpen, setCreateOpen] = useState(false)
  const [editProvider, setEditProvider] = useState<Provider | null>(null)
  const [deleteProvider, setDeleteProvider] = useState<Provider | null>(null)
  const [form, setForm] = useState(emptyForm)
  const [error, setError] = useState<string | null>(null)
  const [isFetchingModels, setIsFetchingModels] = useState(false)

  const providers = useQuery({
    queryKey: ['admin-providers'],
    queryFn: () => apiFetch<{ providers: Provider[] }>('/api/admin/providers'),
    retry: false,
  })

  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession, retry: false })
  const csrf = csrfQuery.data?.csrf_token ?? null

  const fetchModelsFromUpstream = async () => {
    setIsFetchingModels(true)
    try {
      const auth = form.authorization.trim() !== ''
        ? (form.authorization.trim().startsWith('Bearer ') ? form.authorization.trim() : `Bearer ${form.authorization.trim()}`)
        : ''
      const body: Record<string, any> = { url: form.url, proxy: form.proxy }
      if (auth) body.authorization = auth
      const res = await apiFetch<{ models: string[] }>('/api/admin/providers/fetch-models', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify(body),
      })
      setForm((prev) => ({ ...prev, models: JSON.stringify(res?.models ?? [], null, 2) }))
      setError(null)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setIsFetchingModels(false)
    }
  }
  const createMut = useMutation({
    mutationFn: () => {
      const models = parseModels(form.models)
      if (models === null) {
        throw new Error('Models must be a valid JSON array')
      }
      return apiFetch<void>('/api/admin/providers', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({
          id: form.id,
          vendor: form.vendor,
          api_type: form.api_type,
          url: form.url,
          proxy: form.proxy,
          ...(form.authorization.trim() !== '' ? { authorization: form.authorization.trim().startsWith('Bearer ') ? form.authorization.trim() : `Bearer ${form.authorization.trim()}` } : {}),
          models,
        }),
      })
    },
    onSuccess: () => {
      setForm(emptyForm)
      setCreateOpen(false)
      setError(null)
      showToast({ body: 'Provider created.' })
      qc.invalidateQueries({ queryKey: ['admin-providers'] })
      qc.invalidateQueries({ queryKey: ['models'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const updateMut = useMutation({
    mutationFn: () => {
      const models = parseModels(form.models)
      if (models === null) {
        throw new Error('Models must be a valid JSON array')
      }
      return apiFetch<void>(`/api/admin/providers?id=${encodeURIComponent(editProvider!.id)}`, {
        method: 'PUT',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({
          id: editProvider!.id,
          vendor: form.vendor,
          api_type: form.api_type,
          url: form.url,
          proxy: form.proxy,
          ...(form.authorization.trim() !== '' ? { authorization: form.authorization.trim().startsWith('Bearer ') ? form.authorization.trim() : `Bearer ${form.authorization.trim()}` } : {}),
          models,
        }),
      })
    },
    onSuccess: () => {
      setEditProvider(null)
      setError(null)
      showToast({ body: 'Provider updated.' })
      qc.invalidateQueries({ queryKey: ['admin-providers'] })
      qc.invalidateQueries({ queryKey: ['models'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) =>
      apiFetch<void>(`/api/admin/providers?id=${encodeURIComponent(id)}`, {
        method: 'DELETE',
        headers: { 'X-CSRF-Token': csrf ?? '' },
      }),
    onSuccess: () => {
      setDeleteProvider(null)
      setError(null)
      showToast({ body: 'Provider deleted.' })
      qc.invalidateQueries({ queryKey: ['admin-providers'] })
      qc.invalidateQueries({ queryKey: ['models'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const openEdit = (p: Provider) => {
    setError(null)
    setForm({
      id: p.id,
      vendor: p.vendor,
      api_type: p.api_type,
      url: p.url,
      proxy: p.proxy || '',
      authorization: '',
      models: JSON.stringify(p.models || ['*'], null, 2),
    })
    setEditProvider(p)
  }

  const columns = [
    { key: 'id', header: 'ID', renderCell: (p: Provider) => <Text type="body">{p.id}</Text> },
    { key: 'vendor', header: 'Vendor', renderCell: (p: Provider) => <Text type="body">{p.vendor}</Text> },
    { key: 'api_type', header: 'API type', renderCell: (p: Provider) => <Text type="body">{p.api_type}</Text> },
    { key: 'url', header: 'URL', renderCell: (p: Provider) => <Text type="body">{p.url}</Text> },
    { key: 'proxy', header: 'Proxy', renderCell: (p: Provider) => <Text type="body">{p.proxy || '—'}</Text> },
    { key: 'auth', header: 'API key', renderCell: (p: Provider) => <Text type="body">{p.has_authorization ? 'set' : 'none'}</Text> },
    { key: 'models', header: 'Models', renderCell: (p: Provider) => <Text type="body">{(p.models || []).map((m: any) => (typeof m === 'string' ? m : m?.id ?? m)).join(', ') || '—'}</Text> },
    {
      key: 'actions',
      header: 'Actions',
      renderCell: (p: Provider) => (
        <HStack gap={2}>
          <Button label="Edit" variant="ghost" size="sm" onClick={() => openEdit(p)} />
          <Button label="Delete" variant="ghost" size="sm" onClick={() => { setError(null); setDeleteProvider(p) }} />
        </HStack>
      ),
    },
  ]

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>Providers</Heading>
        <Button label="Add provider" onClick={() => { setForm(emptyForm); setError(null); setCreateOpen(true) }} />
      </HStack>

      {error && <Text type="body" color="accent">{error}</Text>}

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Configured providers</Heading>
          {providers.isLoading && <Spinner />}
          {providers.isError && (
            <Text type="body" color="accent">
              Failed to load providers. <button onClick={() => providers.refetch()}>Retry</button>
            </Text>
          )}
          {providers.data && (providers.data.providers ?? []).length === 0 && (
            <Text type="body" color="secondary">No providers configured.</Text>
          )}
          {providers.data && (providers.data.providers ?? []).length > 0 && (
            <Table data={providers.data.providers} idKey="id" hasHover columns={columns} />
          )}
        </VStack>
      </Card>

      {/* Create dialog */}
      <Dialog isOpen={isCreateOpen} onOpenChange={setCreateOpen} purpose="form" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
            <DialogHeader title="Create provider" onOpenChange={setCreateOpen} />
          <TextInput label="ID" value={form.id} onChange={(v) => setForm({ ...form, id: v })} />
          <TextInput label="Vendor" value={form.vendor} onChange={(v) => setForm({ ...form, vendor: v })} />
          <Selector
            label="API type"
            value={form.api_type}
            onChange={(v) => { if (v) setForm({ ...form, api_type: v }) }}
            options={[
              { value: 'chat-completions', label: 'chat-completions' },
              { value: 'messages', label: 'messages' },
              { value: 'responses', label: 'responses' },
              { value: 'systemone', label: 'systemone' },
              { value: 'embeddings', label: 'embeddings' },
              { value: 'moderations', label: 'moderations' },
            ]}
          />
          <TextInput label="URL" value={form.url} onChange={(v) => setForm({ ...form, url: v })} />
          <Collapsible trigger={<Text type="body" weight="medium">Advanced</Text>} defaultIsOpen={false}>
            <TextInput label="Proxy" value={form.proxy} onChange={(v) => setForm({ ...form, proxy: v })} />
          </Collapsible>
          <PasswordInput label="API key (leave blank to skip)" value={form.authorization} onChange={(v) => setForm({ ...form, authorization: v })} />
          <HStack justify="between" align="center">
            <Text type="body" weight="medium">Models (JSON array)</Text>
            <Button label={isFetchingModels ? 'Fetching…' : 'Fetch'} variant="secondary" size="sm" icon={<CloudArrowDownIcon />} onClick={() => { void fetchModelsFromUpstream() }} isDisabled={isFetchingModels || !form.url || !csrf} />
          </HStack>
          <TextArea label="Models (JSON array)" isLabelHidden value={form.models} onChange={(v) => setForm({ ...form, models: v })} rows={4} />
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setCreateOpen(false)} />
            <Button label="Create" onClick={() => createMut.mutate()} isDisabled={!form.id || !form.url || createMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>

      {/* Edit dialog */}
      <Dialog isOpen={!!editProvider} onOpenChange={(open) => { if (!open) setEditProvider(null) }} purpose="form" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Edit provider" onOpenChange={() => setEditProvider(null)} />
          <TextInput label="ID" value={form.id} isReadOnly />
          <TextInput label="Vendor" value={form.vendor} onChange={(v) => setForm({ ...form, vendor: v })} />
          <Selector
            label="API type"
            value={form.api_type}
            onChange={(v) => { if (v) setForm({ ...form, api_type: v }) }}
            options={[
              { value: 'chat-completions', label: 'chat-completions' },
              { value: 'messages', label: 'messages' },
              { value: 'responses', label: 'responses' },
              { value: 'systemone', label: 'systemone' },
              { value: 'embeddings', label: 'embeddings' },
              { value: 'moderations', label: 'moderations' },
            ]}
          />
          <TextInput label="URL" value={form.url} onChange={(v) => setForm({ ...form, url: v })} />
          <Collapsible trigger={<Text type="body" weight="medium">Advanced</Text>} defaultIsOpen={false}>
            <TextInput label="Proxy" value={form.proxy} onChange={(v) => setForm({ ...form, proxy: v })} />
          </Collapsible>
          <PasswordInput label="API key (leave blank to skip)" value={form.authorization} onChange={(v) => setForm({ ...form, authorization: v })} />
          <HStack justify="between" align="center">
            <Text type="body" weight="medium">Models (JSON array)</Text>
            <Button label={isFetchingModels ? 'Fetching…' : 'Fetch'} variant="secondary" size="sm" icon={<CloudArrowDownIcon />} onClick={() => { void fetchModelsFromUpstream() }} isDisabled={isFetchingModels || !form.url || !csrf} />
          </HStack>
          <TextArea label="Models (JSON array)" isLabelHidden value={form.models} onChange={(v) => setForm({ ...form, models: v })} rows={4} />
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setEditProvider(null)} />
            <Button label="Save" onClick={() => updateMut.mutate()} isDisabled={!form.id || !form.url || updateMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>

      {/* Delete dialog */}
      <Dialog isOpen={!!deleteProvider} onOpenChange={(open) => { if (!open) setDeleteProvider(null) }} purpose="required" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Delete provider" onOpenChange={() => setDeleteProvider(null)} />
          <Text type="body">Delete provider “{deleteProvider?.id}”?</Text>
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setDeleteProvider(null)} />
            <Button label="Delete" onClick={() => deleteMut.mutate(deleteProvider!.id)} isDisabled={deleteMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>
    </VStack>
  )
}
