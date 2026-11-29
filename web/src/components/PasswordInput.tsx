import { useState, useRef, useLayoutEffect, type CSSProperties } from 'react'
import { VStack } from '@astryxdesign/core/VStack'
import { TextInput } from '@astryxdesign/core/TextInput'
import { Button } from '@astryxdesign/core/Button'
import { EyeIcon, EyeSlashIcon } from '@heroicons/react/24/outline'

export function PasswordInput({
  label,
  value,
  onChange,
  placeholder,
  size = 'md',
  onEnter,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  placeholder?: string
  size?: 'sm' | 'md' | 'lg'
  onEnter?: () => void
}) {
  const [visible, setVisible] = useState(false)
  const wrapperRef = useRef<HTMLDivElement>(null)
  const [btnStyle, setBtnStyle] = useState<CSSProperties>({ position: 'absolute', right: 8, top: '50%', transform: 'translateY(-50%)' })

  useLayoutEffect(() => {
    const wrapper = wrapperRef.current
    if (!wrapper) return
    const measure = () => {
      const input = wrapper.querySelector('input')
      if (!input) return
      const wRect = wrapper.getBoundingClientRect()
      const iRect = input.getBoundingClientRect()
      const center = iRect.top + iRect.height / 2 - wRect.top
      setBtnStyle({ position: 'absolute', right: 8, top: center, transform: 'translateY(-50%)' })
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(wrapper)
    const input = wrapper.querySelector('input')
    if (input) ro.observe(input)
    // Re-measure after fonts load to correct for late font metric changes.
    if (document.fonts) {
      document.fonts.ready.then(measure).catch(() => {})
    }
    return () => ro.disconnect()
  }, [visible, label, size, placeholder])

  return (
    <VStack ref={wrapperRef} style={{ position: 'relative' }}>
      <TextInput
        label={label}
        type={visible ? 'text' : 'password'}
        value={value}
        onChange={onChange}
        placeholder={placeholder}
        size={size}
        onEnter={onEnter}
        controlStyle={{ paddingRight: 40 }}
      />
      <Button
        label={visible ? 'Hide password' : 'Show password'}
        variant="ghost"
        size="sm"
        onClick={() => setVisible((v) => !v)}
        icon={visible ? <EyeSlashIcon /> : <EyeIcon />}
        isIconOnly
        style={btnStyle}
      />
    </VStack>
  )
}
