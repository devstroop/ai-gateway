import { Navigate, useLocation } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Text } from '@astryxdesign/core/Text'
import { fetchAdminSession } from '../lib/auth'
import { apiFetch } from '../lib/api'

export default function RequireAuth({ children, admin = false }: { children: ReactNode; admin?: boolean }) {
  const location = useLocation()
  const session = useQuery({
    queryKey: ['admin-session'],
    queryFn: fetchAdminSession,
    retry: false,
  })
  const setupStatus = useQuery({
    queryKey: ['setup-status'],
    queryFn: () => apiFetch<{ setup_required: boolean }>('/api/admin/setup/status'),
    retry: false,
    enabled: !session.isPending && (!session.isError || (session.error as { status?: number } | null)?.status === 401) && !session.data,
  })

  if (session.isPending) return <Text type="body">Loading…</Text>
  if (session.isError) {
    const status = (session.error as { status?: number } | null)?.status
    if (status === 403) {
      return <Text type="body">Forbidden.</Text>
    }
    if (status === 401) {
      if (setupStatus.isPending) return <Text type="body">Loading…</Text>
      if (setupStatus.data?.setup_required) return <Navigate to="/setup" state={{ from: location }} replace />
      return <Navigate to="/login" state={{ from: location }} replace />
    }
    // Network/unknown errors: offer retry.
    return (
      <Text type="body">
        Failed to verify session.{' '}
        <button onClick={() => session.refetch()}>Retry</button>
      </Text>
    )
  }
  if (!session.data) {
    if (setupStatus.isPending) return <Text type="body">Loading…</Text>
    if (setupStatus.data?.setup_required) return <Navigate to="/setup" state={{ from: location }} replace />
    return <Navigate to="/login" state={{ from: location }} replace />
  }
  if (admin && session.data.role !== 'admin') {
    return <Navigate to="/dashboard" replace />
  }
  return <>{children}</>
}
