import { useEffect, useRef, useState } from 'react'
import { ConfirmModal } from '../../shared/components'
import type { NativeProfile } from './api'
import { setStopPrompt } from './confirmStop'

export function NativeStopConfirm() {
  const [open, setOpen] = useState(false)
  const [native, setNative] = useState<NativeProfile | null>(null)
  const answer = useRef<((confirmed: boolean) => void) | null>(null)

  const finish = (confirmed: boolean) => {
    answer.current?.(confirmed)
    answer.current = null
    setOpen(false)
  }

  useEffect(() => {
    setStopPrompt(target => new Promise(resolve => {
      answer.current?.(false)
      answer.current = resolve
      setNative(target)
      setOpen(true)
    }))
    return () => setStopPrompt(null)
  }, [])

  return (
    <ConfirmModal
      open={open}
      onClose={() => finish(false)}
      onConfirmStart={() => finish(true)}
      onConfirm={() => undefined}
      title={`关闭整个 ${native?.browserName || '浏览器'}？`}
      content="这是你平时用的浏览器。所有窗口都会关掉，包括其他用户的，网页里没保存的内容会丢失。"
      confirmText="关闭浏览器"
      danger
    />
  )
}
