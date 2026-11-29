export type AdminSession = { username: string; role: string; csrf_token?: string }

export async function fetchAdminSession(): Promise<AdminSession | null> {
  const base = import.meta.env.VITE_API_BASE ?? ''
  const res = await fetch((base || '') + '/api/admin/auth/session', { credentials: 'include' })
  if (res.status === 401) return null
  if (!res.ok) {
    const err = new Error(`${res.status} ${res.statusText}`) as Error & { status?: number }
    err.status = res.status
    throw err
  }
  return res.json() as Promise<AdminSession>
}
