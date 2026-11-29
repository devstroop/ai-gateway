import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Badge } from '@astryxdesign/core/Badge'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Table } from '@astryxdesign/core/Table'
import { Spinner } from '@astryxdesign/core/Spinner'
import { TextInput } from '@astryxdesign/core/TextInput'
import { PasswordInput } from '../components/PasswordInput'
import { Selector } from '@astryxdesign/core/Selector'
import { Dialog, DialogHeader } from '@astryxdesign/core/Dialog'
import { useToast } from '@astryxdesign/core/Toast'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type User = { username: string; role: string }

export default function AdminUsers() {
  const qc = useQueryClient()
  const showToast = useToast()
  const [isCreateOpen, setCreateOpen] = useState(false)
  const [newUsername, setNewUsername] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [newRole, setNewRole] = useState('user')
  const [error, setError] = useState<string | null>(null)

  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession, retry: false })
  const csrf = csrfQuery.data?.csrf_token ?? null

  const users = useQuery({
    queryKey: ['admin-users'],
    queryFn: () => apiFetch<{ users: User[] }>('/api/admin/users'),
    retry: false,
  })

  const createUser = useMutation({
    mutationFn: () =>
      apiFetch<void>('/api/admin/users', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({ username: newUsername, password: newPassword, role: newRole }),
      }),
    onSuccess: () => {
      setNewUsername('')
      setNewPassword('')
      setNewRole('user')
      setError(null)
      setCreateOpen(false)
      showToast({ body: 'User created.' })
      qc.invalidateQueries({ queryKey: ['admin-users'] })
    },
    onError: (e: Error) => setError(e.message),
  })

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>Users</Heading>
        <Button label="Create user" onClick={() => { setNewUsername(''); setNewPassword(''); setNewRole('user'); setError(null); setCreateOpen(true) }} />
      </HStack>

      {error && <Text type="body" color="accent">{error}</Text>}

      <Card>
        <VStack gap={3}>
          <Heading level={2}>Existing users</Heading>
          {users.isLoading && <Spinner />}
          {users.isError && (
            <Text type="body" color="accent">
              Failed to load users. <button onClick={() => users.refetch()}>Retry</button>
            </Text>
          )}
          {users.data && (users.data.users ?? []).length === 0 && !users.isLoading && (
            <Text type="body" color="secondary">No users.</Text>
          )}
          {users.data && (users.data.users ?? []).length > 0 && (
            <Table
              data={users.data.users}
              idKey="username"
              hasHover
              columns={[
                { key: 'username', header: 'Username', renderCell: (u: User) => <Text type="body">{u.username}</Text> },
                { key: 'role', header: 'Role', renderCell: (u: User) => <Badge label={u.role} variant="neutral" /> },
              ]}
            />
          )}
        </VStack>
      </Card>

      <Dialog isOpen={isCreateOpen} onOpenChange={setCreateOpen} purpose="form" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Create user" onOpenChange={setCreateOpen} />
          <TextInput label="Username" value={newUsername} onChange={setNewUsername} onEnter={() => { if (newUsername && newPassword && !createUser.isPending && csrf) createUser.mutate() }} />
          <PasswordInput label="Password" value={newPassword} onChange={setNewPassword} />
          <Selector
            label="Role"
            value={newRole}
            onChange={(v) => { if (v) setNewRole(v) }}
            options={[{ value: 'user', label: 'user' }, { value: 'admin', label: 'admin' }]}
          />
          <HStack gap={3} justify="end">
            <Button label="Cancel" variant="ghost" onClick={() => setCreateOpen(false)} />
            <Button
              label="Create"
              onClick={() => createUser.mutate()}
              isDisabled={!newUsername || !newPassword || createUser.isPending || !csrf}
            />
          </HStack>
        </VStack>
      </Dialog>

    </VStack>
  )
}
