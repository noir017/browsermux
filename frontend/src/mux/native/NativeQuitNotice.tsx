import { useEffect, useState } from 'react'
import { fetchNativeClosedOnQuit } from './api'

// 退出程序的对话框里说明哪些平时使用的浏览器会一起关掉。没走代理桥接的会继续开着，不用提示。
export function NativeQuitNotice({ open }: { open: boolean }) {
  const [names, setNames] = useState<string[]>([])

  useEffect(() => {
    if (open) void fetchNativeClosedOnQuit().then(setNames).catch(() => setNames([]))
  }, [open])

  if (names.length === 0) return null
  return (
    <p className="mb-6 w-full rounded-lg bg-amber-50 px-3 py-2 text-sm leading-6 text-amber-700">
      {names.join('、')} 是你平时用的浏览器，正在走这里的代理。选“退出应用与浏览器”会把它们一起关掉，网页里没保存的内容会丢失。
    </p>
  )
}
