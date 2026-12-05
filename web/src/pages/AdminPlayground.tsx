import { useState, useEffect, useRef } from 'react'
import type * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { VStack } from '@astryxdesign/core/VStack'
import { HStack } from '@astryxdesign/core/HStack'
import { Heading } from '@astryxdesign/core/Heading'
import { Text } from '@astryxdesign/core/Text'
import { Button } from '@astryxdesign/core/Button'
import { Card } from '@astryxdesign/core/Card'
import { TextArea } from '@astryxdesign/core/TextArea'
import { Selector } from '@astryxdesign/core/Selector'
import { Slider } from '@astryxdesign/core/Slider'
import { Grid } from '@astryxdesign/core/Grid'
import { apiFetch } from '../lib/api'
import { fetchAdminSession } from '../lib/auth'

type Model = { id: string }
type StarterCard = { title: string; description: string; prompt: string }

const starterCards: StarterCard[] = [
  { title: 'Watch it reason', description: 'A multi-step logic puzzle that shows its reasoning.', prompt: 'Solve this step by step: If all roses are flowers and some flowers fade quickly, can we conclude that some roses fade quickly?' },
  { title: 'Give it a tool', description: 'A weather tool the model must call — results are auto-mocked.', prompt: 'What is the weather in Paris? Use the get_weather tool.' },
  { title: 'Parse messy data', description: 'Extraction from ugly free-form text, low temperature.', prompt: 'Extract name, email, and company from this: "John Doe, john@acme.com, works at Acme Corp as CEO"' },
]

const reasoningEfforts = ['Default (max)', 'Low', 'Medium', 'High']

export default function AdminPlayground() {
  const models = useQuery({ queryKey: ['models'], queryFn: () => apiFetch<{ data: Model[] }>('/v1/models') })
  const csrfQuery = useQuery({ queryKey: ['admin-session'], queryFn: fetchAdminSession })
  const csrf = csrfQuery.data?.csrf_token ?? null

  // State
  const [model, setModel] = useState('')
  const [reasoningEffort, setReasoningEffort] = useState('Default (max)')
  const [temperature, setTemperature] = useState(0.7)
  const [maxTokens, setMaxTokens] = useState(1)
  const [topP, setTopP] = useState(0.9)
  const [messages, setMessages] = useState<{ id: string; role: string; content: string }[]>([])
  const [prompt, setPrompt] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const initialized = useRef(false)
  useEffect(() => {
    if (!initialized.current && (models.data?.data?.length ?? 0) > 0) {
      setModel(models.data!.data[0].id)
      initialized.current = true
    }
  }, [models.data])

  const selectedModel = models.data?.data?.find(m => m.id === model)

  const run = async (userPrompt: string) => {
    const submitted = userPrompt.trim()
    if (!submitted || !model || !csrf) return
    setError(null)
    setLoading(true)
    const previousMessages = messages
    const userMessage = { id: (typeof crypto !== 'undefined' && crypto.randomUUID ? crypto.randomUUID() : `m-${Date.now()}-${Math.random()}`), role: 'user', content: submitted }
    const newMessages = [...messages, userMessage]
    setMessages(newMessages)
    setPrompt('')
    try {
      const res = await apiFetch<{ choices: { message: { content: string } }[] }>('/v1/chat/completions', {
        method: 'POST',
        headers: csrf ? { 'X-CSRF-Token': csrf } : undefined,
        body: JSON.stringify({
          model: selectedModel?.id || model,
          messages: newMessages.map(({ id, ...m }) => m),
          max_tokens: Math.min(maxTokens * 1024, 4096),
          temperature,
          top_p: topP,
          reasoning_effort: reasoningEffort === 'Default (max)' ? 'max' : reasoningEffort.toLowerCase(),
        }),
      })
      const content = res?.choices?.[0]?.message?.content
      if (typeof content !== 'string' || content === '') {
        throw new Error('Empty or malformed completion response')
      }
      const assistantMessage = { id: (typeof crypto !== 'undefined' && crypto.randomUUID ? crypto.randomUUID() : `m-${Date.now()}-${Math.random()}`), role: 'assistant', content }
      setMessages([...newMessages, assistantMessage])
    } catch (e) {
      setError((e as Error).message)
      setMessages(previousMessages) // rollback
      setPrompt(userPrompt) // restore input on failure
    } finally {
      setLoading(false)
    }
  }

  const handleStarterClick = (prompt: string) => {
    if (loading || !model || !csrf) return
    run(prompt)
  }

  const handleSend = () => {
    if (loading || !model || !csrf) return
    if (prompt.trim()) {
      run(prompt)
    }
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      if (!loading) {
        handleSend()
      }
    }
  }

  return (
    <HStack gap={0} style={{ height: 'calc(100vh - 64px)' }}>
      {/* Left Panel - Controls */}
      <VStack gap={4} style={{ width: '320px', padding: '16px', borderRight: '1px solid var(--border)' }}>
        {/* Model Selector */}
        <VStack gap={2}>
          <Text type="body" color="secondary">MODEL</Text>
          <Selector
            label={model || 'Select model'}
            value={model || null}
            onChange={(v) => setModel(v ?? '')}
            options={(models.data?.data ?? []).map((m) => ({ value: m.id, label: m.id }))}
            placeholder="Select a model"
            hasClear
          />
        </VStack>

        {/* Reasoning Effort */}
        <VStack gap={2}>
          <Text type="body" color="secondary">Reasoning effort</Text>
          <Selector
            label={reasoningEffort}
            value={reasoningEffort}
            onChange={(v) => setReasoningEffort(v ?? 'Default (max)')}
            options={reasoningEfforts.map(e => ({ value: e, label: e }))}
            hasClear
          />
        </VStack>

        {/* Tools */}
        <VStack gap={2}>
          <Text type="body" color="secondary">TOOLS</Text>
          <Card>
            <VStack gap={2}>
              <Text type="body">No tools yet</Text>
              <Text type="body" color="secondary">Describe a function the model may call. It shows up here.</Text>
              <Button label="+ Add tool" variant="secondary" onClick={() => {}} isDisabled />
            </VStack>
          </Card>
        </VStack>

        {/* Advanced */}
        <VStack gap={3}>
          <Text type="body" color="secondary">ADVANCED</Text>
          <VStack gap={2}>
            <HStack justify="between">
              <Text type="body">Temperature</Text>
              <Text type="body">{temperature.toFixed(1)}</Text>
            </HStack>
            <Slider label="Temperature" value={temperature} onChange={setTemperature} min={0} max={1} step={0.1} isLabelHidden />
          </VStack>
          <VStack gap={2}>
            <HStack justify="between">
              <Text type="body">Max tokens</Text>
              <Text type="body">{maxTokens}k</Text>
            </HStack>
            <Slider label="Max tokens" value={maxTokens} onChange={setMaxTokens} min={1} max={4} step={1} isLabelHidden />
          </VStack>
          <VStack gap={2}>
            <HStack justify="between">
              <Text type="body">Top P</Text>
              <Text type="body">{topP.toFixed(1)}</Text>
            </HStack>
            <Slider label="Top P" value={topP} onChange={setTopP} min={0} max={1} step={0.1} isLabelHidden />
          </VStack>
        </VStack>
      </VStack>

      {/* Right Panel - Chat */}
      <VStack gap={0} style={{ flex: 1, padding: '24px' }}>
        {/* Header */}
        <HStack justify="between" align="center" style={{ marginBottom: '16px' }}>
          <Heading level={2}>Try the model</Heading>
          <Button label="< /> Get code" variant="secondary" onClick={() => {}} isDisabled />
        </HStack>
        <Text type="body" color="secondary" style={{ marginBottom: '24px' }}>Pick a starting point, or just type below.</Text>

        {/* Starter Cards */}
        {messages.length === 0 && (
          <Grid columns={3} gap={3}>
            {starterCards.map((card, i) => (
              <Card key={i} role="button" tabIndex={0} onClick={() => handleStarterClick(card.prompt)} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleStarterClick(card.prompt) } }} style={{ cursor: loading ? 'default' : 'pointer', padding: '16px', opacity: loading ? 0.5 : 1, pointerEvents: loading ? 'none' : 'auto' }}>
                <VStack gap={1}>
                  <Heading level={4}>{card.title}</Heading>
                  <Text type="body" color="secondary">{card.description}</Text>
                </VStack>
              </Card>
            ))}
          </Grid>
        )}

        {/* Messages */}
        <VStack gap={3} style={{ flex: 1, overflowY: 'auto', marginTop: messages.length > 0 ? '16px' : '0' }}>
          {messages.map((msg) => (
            <Card key={msg.id} style={{ padding: '12px', background: msg.role === 'user' ? 'var(--bg-muted)' : 'var(--bg)' }}>
              <VStack gap={1}>
                <Text type="body" weight="bold">{msg.role === 'user' ? 'User' : 'Assistant'}</Text>
                <Text type="body" style={{ whiteSpace: 'pre-wrap' }}>{msg.content}</Text>
              </VStack>
            </Card>
          ))}
          {loading && (
            <Card style={{ padding: '12px' }}>
              <Text type="body" color="secondary">Thinking...</Text>
            </Card>
          )}
          {error && (
            <Card style={{ padding: '12px', border: '1px solid var(--danger)' }}>
              <Text type="body" color="accent">{error}</Text>
            </Card>
          )}
        </VStack>

        {/* Input */}
        <HStack gap={2} style={{ marginTop: '16px', paddingTop: '16px', borderTop: '1px solid var(--border)' }}>
          <TextArea
            label="Message"
            value={prompt}
            onChange={setPrompt}
            onKeyDown={handleKeyDown}
            placeholder="How many Rs in 'strawberry'?"
            rows={2}
            isLabelHidden
            isDisabled={loading}
          />
          <Button label="Send" onClick={handleSend} isDisabled={!prompt.trim() || loading || !model || !csrf} isLoading={loading} />
        </HStack>
      </VStack>
    </HStack>
  )
}
