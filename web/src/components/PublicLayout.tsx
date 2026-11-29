import { Outlet, useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useToast } from '@astryxdesign/core/Toast'
import { TopNav } from '@astryxdesign/core/TopNav'
import { Text } from '@astryxdesign/core/Text'
import { Icon } from '@astryxdesign/core/Icon'
import { CpuChipIcon, SunIcon, MoonIcon, ComputerDesktopIcon } from '@heroicons/react/24/outline'
import { HStack } from '@astryxdesign/core/HStack'
import { Button } from '@astryxdesign/core/Button'
import { VStack } from '@astryxdesign/core/VStack'
import { Avatar } from '@astryxdesign/core/Avatar'
import { DropdownMenu } from '@astryxdesign/core/DropdownMenu'
import { useThemeMode } from '../lib/themeMode'
import { fetchAdminSession } from '../lib/auth'
import { apiFetch } from '../lib/api'

export default function PublicLayout() {
  const { mode, setMode } = useThemeMode()
  const qc = useQueryClient()
  const showToast = useToast()
  const navigate = useNavigate()
  const session = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession, retry: false })
  const username = session.data?.username ?? null
  const logout = async () => {
    try {
      await apiFetch<void>('/api/admin/auth/logout', { method: 'POST', headers: { 'X-CSRF-Token': session.data?.csrf_token ?? '' } })
      qc.clear()
      navigate('/login', { replace: true })
    } catch (e) {
      showToast({ body: (e as Error).message || 'Logout failed' })
    }
  }
  return (
    <VStack gap={0} style={{ minHeight: '100vh' }}>
      <TopNav
        heading={
          <HStack gap={2} align="center">
            <Icon icon={CpuChipIcon} size="sm" />
            <Text type="body" weight="bold">AI Gateway</Text>
          </HStack>
        }
        endContent={
          <HStack gap={2} align="center">
            <Button
              label={`Theme: ${mode}`}
              variant="ghost"
              isIconOnly
              onClick={() => setMode(mode === 'light' ? 'dark' : mode === 'dark' ? 'system' : 'light')}
              icon={mode === 'dark' ? <SunIcon /> : mode === 'system' ? <ComputerDesktopIcon /> : <MoonIcon />}
            />
            {username && (
              <DropdownMenu
                items={[{ label: "Log out", onClick: () => { void logout() } }]}
                renderTrigger={(props) => <Avatar name={username} size="sm" {...props} />}
                alignment="end"
              />
            )}
          </HStack>
        }
      />
      <VStack gap={4} style={{ flex: 1, maxWidth: 960, margin: '0 auto', width: '100%' }}>
        <Outlet />
      </VStack>
    </VStack>
  )
}
