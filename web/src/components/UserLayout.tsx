import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { AppShell } from '@astryxdesign/core/AppShell'
import { SideNav, SideNavItem } from '@astryxdesign/core/SideNav'
import { TopNav } from '@astryxdesign/core/TopNav'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Text } from '@astryxdesign/core/Text'
import { Dialog, DialogHeader } from '@astryxdesign/core/Dialog'
import { Button } from '@astryxdesign/core/Button'
import { Avatar } from '@astryxdesign/core/Avatar'
import { DropdownMenu } from '@astryxdesign/core/DropdownMenu'
import { Icon } from '@astryxdesign/core/Icon'
import { CpuChipIcon, ChatBubbleLeftRightIcon, HomeIcon, MoonIcon, SunIcon, HeartIcon, ComputerDesktopIcon } from '@heroicons/react/24/outline'
import { useThemeMode } from '../lib/themeMode'
import { useToast } from '@astryxdesign/core/Toast'
import { fetchAdminSession } from '../lib/auth'
import { apiFetch } from '../lib/api'

export default function UserLayout() {
  const { mode, setMode } = useThemeMode()
  const location = useLocation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const showToast = useToast()
  const session = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession, retry: false })


  const health = useQuery({ queryKey: ['health'], queryFn: () => apiFetch<{ status?: string }>('/health') })
  const toggleTheme = () => setMode(mode === 'light' ? 'dark' : mode === 'dark' ? 'system' : 'light')
  const username = session.data?.username ?? 'User'
  const [healthOpen, setHealthOpen] = useState(false)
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
    <AppShell
      contentPadding={6}
      topNav={
        <TopNav
          heading={
            <HStack gap={2} align="center" paddingInlineStart={2}>
              <Icon icon={CpuChipIcon} size="sm" />
              <Text type="body" weight="bold">AI Gateway</Text>
            </HStack>
          }
          endContent={
            <HStack gap={2} align="center" paddingInlineEnd={2}>
              <Button label="Health" variant="ghost" isIconOnly onClick={() => setHealthOpen(true)} icon={<HeartIcon />} />
              <Button label={`Theme: ${mode}`} variant="ghost" isIconOnly onClick={toggleTheme} icon={mode === 'dark' ? <SunIcon /> : mode === 'system' ? <ComputerDesktopIcon /> : <MoonIcon />} />
              {session.data ? (
                <DropdownMenu
                  items={[{ label: "Log out", onClick: () => { void logout() } }]}
                  renderTrigger={(props) => <Avatar name={username} size="sm" {...props} />}
                  alignment="end"
                />
              ) : null}
            </HStack>
          }
        />
      }
      sideNav={
        <SideNav>
          <SideNavItem
            label="Dashboard"
            icon={HomeIcon}
            isSelected={location.pathname === '/dashboard'}
            onClick={() => navigate('/dashboard')}
          />
          <SideNavItem
            label="Chat"
            icon={ChatBubbleLeftRightIcon}
            isSelected={location.pathname === '/chat'}
            onClick={() => navigate('/chat')}
          />
        </SideNav>
      }
    >
      <Outlet />
      <Dialog isOpen={healthOpen} onOpenChange={setHealthOpen} purpose="info" width={480} padding={0} maxHeight="90dvh">
        <VStack gap={4} padding={4} style={{ overflow: "auto" }}>
          <DialogHeader title="Health & Status" onOpenChange={setHealthOpen} />
          <Text type="body">Gateway: {health.isPending ? 'checking…' : health.data?.status ?? 'unknown'}</Text>
          <HStack gap={3} justify="end">
            <Button label="Refresh" onClick={() => health.refetch()} />
            <Button label="Close" variant="ghost" onClick={() => setHealthOpen(false)} />
          </HStack>
        </VStack>
      </Dialog>
    </AppShell>
  )
}