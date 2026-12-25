import { useEffect } from 'react'
import { toast } from '../../shared/components'
import { EventsOn } from '../../wailsjs/runtime/runtime'

const NOTICE_MS = 12_000

/** 代理有变化、会影响实例出口时通知用户，不管当前停在哪个页面。 */
export function useProxyNotices() {
  useEffect(() => {
    if (!(window as any).runtime?.EventsOn) return
    const offRefreshed = EventsOn('proxy:sources:refreshed', (data: { sourceId?: string; profileNotices?: string[] }) => {
      const notices = data?.profileNotices || []
      if (notices.length === 0) return
      toast.warning(notices.join('\n'), NOTICE_MS, {
        title: `订阅刷新后，${notices.length} 个实例的代理有变化`,
        source: 'runtime',
        dedupeKey: `proxy:sources:refreshed:${data.sourceId}`,
        persistent: true,
        action: { type: 'navigate', label: '查看实例', path: '/browser/list' },
      })
    })
    return () => {
      offRefreshed?.()
    }
  }, [])
}
