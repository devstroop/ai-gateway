import { useNavigate } from 'react-router-dom'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { Grid } from '@astryxdesign/core/Grid'
import { Icon } from '@astryxdesign/core/Icon'
import { CpuChipIcon, ServerStackIcon, UserGroupIcon } from '@heroicons/react/24/outline'

export default function Home() {
  const navigate = useNavigate()
  return (
    <VStack gap={8}>
      <VStack gap={3} hAlign="center">
        <Icon icon={CpuChipIcon} size="lg" />
        <Heading level={1}>AI Gateway</Heading>
        <Text type="body" color="secondary" size="lg">
          A unified control plane for your AI providers, models, and teams.
        </Text>
        <HStack gap={3}>
          <Button label="Sign in" size="lg" onClick={() => navigate('/login')} />
          <Button label="Explore dashboard" variant="secondary" size="lg" onClick={() => navigate('/dashboard')} />
        </HStack>
      </VStack>

      <Grid columns={{ minWidth: 260, max: 3 }} gap={4}>
        <Card>
          <VStack gap={2}>
            <Icon icon={ServerStackIcon} size="lg" />
            <Heading level={3}>Providers</Heading>
            <Text type="body" color="secondary">
              Connect and manage multiple AI providers from one place.
            </Text>
          </VStack>
        </Card>
        <Card>
          <VStack gap={2}>
            <Icon icon={CpuChipIcon} size="lg" />
            <Heading level={3}>Models</Heading>
            <Text type="body" color="secondary">
              Discover and route to the right model for every task.
            </Text>
          </VStack>
        </Card>
        <Card>
          <VStack gap={2}>
            <Icon icon={UserGroupIcon} size="lg" />
            <Heading level={3}>Teams</Heading>
            <Text type="body" color="secondary">
              Manage users, roles, and access with ease.
            </Text>
          </VStack>
        </Card>
      </Grid>

      <Card>
        <VStack gap={3}>
          <Heading level={2}>How it works</Heading>
          <VStack gap={2}>
            <Text type="body">1. Connect your AI providers in config.toml.</Text>
            <Text type="body">2. Discover models and route requests through the gateway.</Text>
            <Text type="body">3. Manage users, roles, and runtime settings from the admin console.</Text>
          </VStack>
        </VStack>
      </Card>

      <Text type="supporting" color="secondary" justify="center">
        © AI Gateway — Powered by Devstroop
      </Text>
    </VStack>
  )
}
