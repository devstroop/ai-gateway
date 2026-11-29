import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Routes, Route } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Theme } from '@astryxdesign/core/theme'
import { LayerProvider } from '@astryxdesign/core/Layer'
import { themes, defaultThemeSlug } from './astryx-themes'
import '@astryxdesign/core/reset.css'
import '@astryxdesign/core/astryx.css'
import { ThemeModeProvider, useThemeMode } from './lib/themeMode'
import PublicLayout from './components/PublicLayout'
import AuthLayout from './components/AuthLayout'
import AdminLayout from './components/AdminLayout'
import UserLayout from './components/UserLayout'
import Dashboard from './pages/Dashboard'
import Home from './pages/Home'
import Chat from './pages/Chat'
import AdminUsers from './pages/AdminUsers'
import AdminSettings from './pages/AdminSettings'
import AdminProviders from './pages/AdminProviders'
import AdminModels from './pages/AdminModels'
import AdminPlayground from './pages/AdminPlayground'
import AdminConfig from './pages/AdminConfig'
import AdminLogs from './pages/AdminLogs'
import AdminUsage from './pages/AdminUsage'
import AdminAudit from './pages/AdminAudit'
import AdminSessions from './pages/AdminSessions'
import AdminApiKeys from './pages/AdminApiKeys'
import Login from './pages/Login'
import Setup from './pages/Setup'
import RequireAuth from './components/RequireAuth'

const queryClient = new QueryClient()

function ThemedApp() {
  const { mode } = useThemeMode()
  return (
    <Theme theme={themes[defaultThemeSlug]} mode={mode}>
      <LayerProvider>
        <BrowserRouter>
        <Routes>
          <Route element={<PublicLayout />}>
            <Route index element={<Home />} />
            <Route path="login" element={<Login />} />
            <Route path="setup" element={<Setup />} />
          </Route>
          <Route element={<AuthLayout />}>
            <Route element={<RequireAuth><UserLayout /></RequireAuth>}>
              <Route path="chat" element={<Chat />} />
              <Route path="dashboard" element={<Dashboard />} />
            </Route>
          </Route>
          <Route path="admin" element={<RequireAuth admin><AdminLayout /></RequireAuth>}>
            <Route index element={<Dashboard />} />
            <Route path="dashboard" element={<Dashboard />} />
            <Route path="users" element={<AdminUsers />} />
            <Route path="settings" element={<AdminSettings />} />
            <Route path="providers" element={<AdminProviders />} />
            <Route path="sessions" element={<AdminSessions />} />
            <Route path="api-keys" element={<AdminApiKeys />} />
            <Route path="audit" element={<AdminAudit />} />
            <Route path="usage" element={<AdminUsage />} />
            <Route path="logs" element={<AdminLogs />} />
            <Route path="config" element={<AdminConfig />} />
            <Route path="models" element={<AdminModels />} />
            <Route path="playground" element={<AdminPlayground />} />
          </Route>
        </Routes>
      </BrowserRouter>
      </LayerProvider>
    </Theme>
  )
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ThemeModeProvider>
        <ThemedApp />
      </ThemeModeProvider>
    </QueryClientProvider>
  </StrictMode>,
)
