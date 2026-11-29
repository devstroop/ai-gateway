import { useState, useEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { TextArea } from '@astryxdesign/core/TextArea'
import { Selector } from '@astryxdesign/core/Selector'
import { Badge } from '@astryxdesign/core/Badge'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type Model = { id: string }

export default function AdminPlayground() {
  const models = useQuery({ queryKey: ['models'], queryFn: () => apiFetch<{ data: Model[] }>('/v1/models') })
  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession })
  const csrf = csrfQuery.data?.csrf_token ?? null
  const [model, setModel] = useState('')
  const initialized = useRef(false)
  useEffect(() => {
    if (!initialized.current && (models.data?.data?.length ?? 0) > 0) {
      setModel(models.data!.data[0].id)
      initialized.current = true
    }
  }, [models.data])
  const [prompt, setPrompt] = useState('')
  const [output, setOutput] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const selectedModel = model

  const run = async () => {
    setError(null)
    setOutput('')
    setLoading(true)
    try {
      const res = await apiFetch<{ choices: { message: { content: string } }[] }>('/v1/chat/completions', {
        method: 'POST',
        headers: csrf ? { 'X-CSRF-Token': csrf } : undefined,
        body: JSON.stringify({ model: selectedModel, messages: [{ role: 'user', content: prompt }], max_tokens: 256 }),
      })
      setOutput(res?.choices?.[0]?.message?.content ?? '')
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setLoading(false)
    }
  }

  return (
    <VStack gap={6}>
      <HStack justify="between" align="center">
        <Heading level={1}>Playground</Heading>
        <Badge label={loading ? 'running…' : 'idle'} variant={loading ? 'info' : 'neutral'} />
      </HStack>

      <Card>
        <VStack gap={3}>
          <Selector
            label="Model"
            value={selectedModel || null}
            onChange={(v) => setModel(v ?? '')}
            options={(models.data?.data ?? []).map((m) => ({ value: m.id, label: m.id }))}
            placeholder="Select a model"
            hasClear
          />
          <TextArea label="Prompt" value={prompt} onChange={setPrompt} placeholder="Type a prompt…" />
          <HStack gap={3}>
            <Button label="Run" onClick={run} isDisabled={!prompt.trim() || loading || !selectedModel || !csrf} isLoading={loading} />
            <Button label="Clear" variant="secondary" onClick={() => { setPrompt(''); setOutput(''); setError(null) }} />
          </HStack>
          {error && <Text type="body" color="accent">{error}</Text>}
          {output && (
            <Card>
              <VStack gap={2}>
                <Heading level={3}>Output</Heading>
                <Text type="body" style={{ whiteSpace: 'pre-wrap' }}>{output}</Text>
              </VStack>
            </Card>
          )}
        </VStack>
      </Card>
    </VStack>
  )
}
