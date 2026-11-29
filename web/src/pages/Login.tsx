import { useState, useEffect } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate, useLocation } from 'react-router-dom'
import { Center } from '@astryxdesign/core/Center'
import { VStack } from '@astryxdesign/core/VStack'
import { Text } from '@astryxdesign/core/Text'
import { Heading } from '@astryxdesign/core/Heading'
import { TextInput } from '@astryxdesign/core/TextInput'
import { PasswordInput } from '../components/PasswordInput'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Icon } from '@astryxdesign/core/Icon'
import { Banner } from '@astryxdesign/core/Banner'
import { CpuChipIcon } from '@heroicons/react/24/outline'
import { apiFetch } from '../lib/api'

export default function Login() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const location = useLocation()
  const setupStatus = useQuery({
    queryKey: ['setup-status'],
    queryFn: () => apiFetch<{ setup_required: boolean }>('/api/admin/setup/status'),
    retry: 2,
  })
  useEffect(() => {
    qc.invalidateQueries({ queryKey: ['setup-status'] })
  }, [qc])

  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)

  const loginMut = useMutation({
    mutationFn: () =>
      apiFetch<{ csrf_token: string; username: string; role: string }>('/api/admin/auth/login', {
        method: 'POST',
        body: JSON.stringify({ username, password }),
      }) as Promise<{ csrf_token: string; username: string; role: string }>,
    onSuccess: (data: { csrf_token: string; username: string; role: string }) => {
      setError(null)
      qc.clear()
      qc.setQueryData(['admin-session'], { username: data.username, role: data.role, csrf_token: data.csrf_token })
      qc.setQueryData(['setup-status'], { setup_required: false })
      const rawFrom = (location.state as { from?: { pathname?: string } } | null)?.from?.pathname
      const isSafePath = typeof rawFrom === 'string' && rawFrom.startsWith('/') && !rawFrom.startsWith('//') && /^\/[A-Za-z0-9/_-]*$/.test(rawFrom) && !rawFrom.includes('..') && !rawFrom.includes('\\') && !rawFrom.includes('\n')
      const isAuthRoute = typeof rawFrom === 'string' && (/^\/login\/?$/i.test(rawFrom) || /^\/setup\/?$/i.test(rawFrom))
      const fallback = data.role === 'admin' ? '/admin' : '/dashboard'
      const isAdminPath = typeof rawFrom === 'string' && rawFrom.startsWith('/admin')
      const from = (isSafePath && !isAuthRoute && !(isAdminPath && data.role !== 'admin')) ? rawFrom : fallback
      navigate(from, { replace: true })
    },
    onError: (e: Error) => setError(e.message),
  })

  useEffect(() => {
    if (setupStatus.data?.setup_required && !loginMut.isSuccess && !loginMut.isPending) {
      navigate('/setup', { state: location.state, replace: true })
    }
  }, [setupStatus.data, navigate, location.state, loginMut.isSuccess, loginMut.isPending])

  return (
    <Center role="main" axis="both" padding={6}>
      <VStack gap={4} style={{ width: '100%', maxWidth: 400 }}>
        <VStack gap={2} hAlign="center">
          <Icon icon={CpuChipIcon} size="lg" />
          <Text type="body" weight="bold" size="lg">
            AI Gateway
          </Text>
        </VStack>

        <Card padding={8} width="100%">
          <VStack gap={4} hAlign="stretch">
            <VStack gap={1} hAlign="center">
              <Heading level={2} accessibilityLevel={1}>
                Sign in
              </Heading>
              <Text type="body" color="secondary" size="sm">
                Enter your credentials to continue
              </Text>
            </VStack>

            {error && <Banner status="error" title={error} container="card" />}

            <TextInput
              label="Username"
              value={username}
              onChange={setUsername}
              placeholder="your username"
              onEnter={() => { if (username && password && !loginMut.isPending) loginMut.mutate() }}
              size="lg"
            />

            <PasswordInput
              label="Password"
              value={password}
              onChange={setPassword}
              placeholder="Enter your password"
              onEnter={() => { if (username && password && !loginMut.isPending) loginMut.mutate() }}
              size="lg"
            />

            <Button
              label="Sign in"
              variant="primary"
              size="lg"
              isLoading={loginMut.isPending}
              isDisabled={!username || !password || loginMut.isPending}
              onClick={() => loginMut.mutate()}
            />
          </VStack>
        </Card>
      </VStack>
    </Center>
  )
}
