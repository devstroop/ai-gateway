import { Outlet } from 'react-router-dom'
import { VStack } from '@astryxdesign/core/VStack'

export default function AuthLayout() {
  return (
    <VStack gap={4} style={{ minHeight: '100vh' }}>
      <Outlet />
    </VStack>
  )
}
