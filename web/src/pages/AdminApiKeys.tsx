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
import { useToast } from '@astryxdesign/core/Toast'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type Key = { name: string; role: string; owner: string }

export default function AdminApiKeys() {
  const qc = useQueryClient()
  const showToast = useToast()
  const [isCreateOpen, setCreateOpen] = useState(false)
  const [deleteName, setDeleteName] = useState<string | null>(null)
  const [secret, setSecret] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [role, setRole] = useState('user')
  const [owner, setOwner] = useState('')
  const [error, setError] = useState<string | null>(null)

  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession })
  const csrf = csrfQuery.data?.csrf_token ?? null

  const keys = useQuery({ queryKey: ['admin-api-keys'], queryFn: () => apiFetch<{ keys: Key[] }>('/api/admin/api-keys') })

  const createMut = useMutation({
    mutationFn: () =>
      apiFetch<{ name: string; secret: string }>('/api/admin/api-keys', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({ name, role, owner }),
      }),
    onSuccess: (data) => {
      setName('')
      setRole('user')
      setOwner('')
      setError(null)
      setCreateOpen(false)
      setSecret(data?.secret ?? null)
      showToast({ body: 'API key created.' })
      qc.invalidateQueries({ queryKey: ['admin-api-keys'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const deleteMut = useMutation({
    mutationFn: (n: string) =>
      apiFetch<void>(`/api/admin/api-keys?name=${encodeURIComponent(n)}`, {
        method: 'DELETE',
        headers: { 'X-CSRF-Token': csrf ?? '' },
      }),
    onSuccess: () => {
      setDeleteName(null)
      setError(null)
      showToast({ body: 'API key deleted.' })
      qc.invalidateQueries({ queryKey: ['admin-api-keys'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  const columns = [
    { key: 'name', header: 'Name', renderCell: (k: Key) => <Text type="body">{k.name}</Text> },
    { key: 'role', header: 'Role', renderCell: (k: Key) => <Text type="body">{k.role}</Text> },
    { key: 'owner', header: 'Owner', renderCell: (k: Key) => <Text type="body">{k.owner}</Text> },
    {
      key: 'actions',
      header: 'Actions',
      renderCell: (k: Key) => (
        <Button label="Delete" variant="ghost" size="sm" onClick={() => { setError(null); setDeleteName(k.name) }} />
      ),
    },
  ]

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>API Keys</Heading>
        <Button label="Create key" onClick={() => { setName(''); setRole('user'); setOwner(''); setError(null); setCreateOpen(true) }} />
      </HStack>

      {error && <Text type="body" color="accent">{error}</Text>}

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Configured keys</Heading>
          {keys.isLoading && <Spinner />}
          {keys.isError && (
            <Text type="body" color="accent">
              Failed to load keys. <button onClick={() => keys.refetch()}>Retry</button>
            </Text>
          )}
          {keys.data && (keys.data.keys ?? []).length === 0 && (
            <Text type="body" color="secondary">No keys configured.</Text>
          )}
          {keys.data && (keys.data.keys ?? []).length > 0 && (
            <Table data={keys.data.keys} idKey="name" hasHover columns={columns} />
          )}
        </VStack>
      </Card>

      {/* Create dialog */}
      <Dialog isOpen={isCreateOpen} onOpenChange={setCreateOpen} purpose="form" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: 'auto' }}>
          <DialogHeader title="Create API key" onOpenChange={setCreateOpen} />
          <TextInput label="Name" value={name} onChange={setName} />
          <Selector
            label="Role"
            value={role}
            onChange={(v) => { if (v) setRole(v) }}
            options={[{ value: 'user', label: 'user' }, { value: 'admin', label: 'admin' }]}
          />
          <TextInput label="Owner" value={owner} onChange={setOwner} />
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setCreateOpen(false)} />
            <Button label="Create" onClick={() => createMut.mutate()} isDisabled={!name || createMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>

      {/* Secret dialog */}
      <Dialog isOpen={secret !== null} onOpenChange={(open) => { if (!open) setSecret(null) }} purpose="info" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: 'auto' }}>
          <DialogHeader title="API key created" onOpenChange={() => setSecret(null)} />
          <Text type="body">Save this secret now — it will not be shown again.</Text>
          <Text type="code">{secret}</Text>
          <HStack justify="end">
            <Button label="Close" variant="ghost" onClick={() => setSecret(null)} />
          </HStack>
        </VStack>
      </Dialog>

      {/* Delete dialog */}
      <Dialog isOpen={deleteName !== null} onOpenChange={(open) => { if (!open) setDeleteName(null) }} purpose="required" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: 'auto' }}>
          <DialogHeader title="Delete API key" onOpenChange={() => setDeleteName(null)} />
          <Text type="body">Delete key “{deleteName}”?</Text>
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setDeleteName(null)} />
            <Button label="Delete" onClick={() => deleteMut.mutate(deleteName!)} isDisabled={deleteMut.isPending || !csrf} />
          </HStack>
        </VStack>
      </Dialog>
    </VStack>
  )
}
