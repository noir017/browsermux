import { useEffect, useState } from 'react'

// 多个组件要用同样的后端数据时，只请求一次，再通知所有使用者。
export function createStore<T>(load: () => Promise<T>, initial: T) {
  let value = initial
  let pending: Promise<void> | null = null
  const listeners = new Set<(value: T) => void>()
  const refresh = () => {
    pending ??= load()
      .then(next => {
        value = next
        listeners.forEach(listener => listener(next))
      })
      .catch(() => undefined)
      .finally(() => { pending = null })
    return pending
  }
  const useStore = () => {
    const [state, setState] = useState(value)
    useEffect(() => {
      listeners.add(setState)
      setState(value)
      void refresh()
      return () => { listeners.delete(setState) }
    }, [])
    return state
  }
  return { useStore, refresh, current: () => value }
}
