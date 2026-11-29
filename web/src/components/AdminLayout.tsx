import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useState, useEffect } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { AppShell } from '@astryxdesign/core/AppShell'
import { SideNav, SideNavItem } from '@astryxdesign/core/SideNav'
import { TopNav } from '@astryxdesign/core/TopNav'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Text } from '@astryxdesign/core/Text'
import { Badge } from '@astryxdesign/core/Badge'
import { Dialog, DialogHeader } from '@astryxdesign/core/Dialog'
import { Button } from '@astryxdesign/core/Button'
import { Avatar } from '@astryxdesign/core/Avatar'
import { DropdownMenu } from '@astryxdesign/core/DropdownMenu'
import { Icon } from '@astryxdesign/core/Icon'
import { CpuChipIcon, UsersIcon, Cog6ToothIcon, CircleStackIcon, KeyIcon, ClockIcon, DocumentTextIcon, ChartBarIcon, AdjustmentsHorizontalIcon, HeartIcon, MoonIcon, SunIcon, ComputerDesktopIcon, BeakerIcon } from '@heroicons/react/24/outline'
import { useThemeMode } from '../lib/themeMode'
import { useToast } from '@astryxdesign/core/Toast'
import { fetchAdminSession } from '../lib/auth'
import { apiFetch } from '../lib/api'

export default function AdminLayout() {
  const { mode, setMode } = useThemeMode()
  const location = useLocation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const showToast = useToast()
  const session = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession, retry: false })
  useEffect(() => {
    const status = (session.error as { status?: number } | null)?.status
    if (!session.isPending && session.isError && status === 401) {
      navigate('/login', { replace: true })
    }
  }, [session.isPending, session.isError, session.error, navigate])

  const health = useQuery({ queryKey: ['health'], queryFn: () => apiFetch<{ status?: string }>('/health') })
  const toggleTheme = () => setMode(mode === 'light' ? 'dark' : mode === 'dark' ? 'system' : 'light')
  const username = session.data?.username ?? 'Admin'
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
              <Badge label="Admin" variant="neutral" />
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
        <SideNav
          footer={
            <>
              <SideNavItem
                label="Audit"
                icon={DocumentTextIcon}
                isSelected={location.pathname === '/admin/audit'}
                onClick={() => navigate('/admin/audit')}
              />
              <SideNavItem
                label="Logs"
                icon={DocumentTextIcon}
                isSelected={location.pathname === '/admin/logs'}
                onClick={() => navigate('/admin/logs')}
              />
              <SideNavItem
                label="Settings"
                icon={Cog6ToothIcon}
                isSelected={location.pathname === '/admin/settings'}
                onClick={() => navigate('/admin/settings')}
              />
            </>
          }
        >
          <SideNavItem
            label="Dashboard"
            icon={CpuChipIcon}
            isSelected={location.pathname === '/admin' || location.pathname === '/admin/dashboard'}
            onClick={() => navigate('/admin')}
          />
          <SideNavItem label="Playground" icon={BeakerIcon} isSelected={location.pathname === '/admin/playground'} onClick={() => navigate('/admin/playground')} />
          <SideNavItem
            label="Providers"
            icon={CircleStackIcon}
            isSelected={location.pathname === '/admin/providers'}
            onClick={() => navigate('/admin/providers')}
          />
          <SideNavItem label="Usage" icon={ChartBarIcon} isSelected={location.pathname === '/admin/usage'} onClick={() => navigate('/admin/usage')} />
          <SideNavItem label="Config" icon={AdjustmentsHorizontalIcon} isSelected={location.pathname === '/admin/config'} onClick={() => navigate('/admin/config')} />
          <SideNavItem label="Models" icon={CircleStackIcon} isSelected={location.pathname === '/admin/models'} onClick={() => navigate('/admin/models')} />
          <SideNavItem
            label="API Keys"
            icon={KeyIcon}
            isSelected={location.pathname === '/admin/api-keys'}
            onClick={() => navigate('/admin/api-keys')}
          />
          <SideNavItem
            label="Users"
            icon={UsersIcon}
            isSelected={location.pathname === '/admin/users'}
            onClick={() => navigate('/admin/users')}
          />
          <SideNavItem
            label="Sessions"
            icon={ClockIcon}
            isSelected={location.pathname === '/admin/sessions'}
            onClick={() => navigate('/admin/sessions')}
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
