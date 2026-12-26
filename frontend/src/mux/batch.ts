import { useEffect } from 'react'

// 批量操作是页面里一个个循环调用的，离开页面就停在半路。

/** 批量操作进行中关闭、刷新页面时，让浏览器先问一下。 */
export function useBatchLeaveWarning(running: boolean) {
  useEffect(() => {
    if (!running) return
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = '' // 旧浏览器要设这个才会问
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [running])
}
