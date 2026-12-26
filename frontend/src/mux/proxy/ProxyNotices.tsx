import { useEffect, useState } from 'react'
import { Button, toast } from '../../shared/components'
import { useNotificationStore } from '../../store/notificationStore'
import { BrowserProxySwitchAndRestart, BrowserProxySwitchDismiss, BrowserProxySwitchSuggestions } from '../../wailsjs/go/main/App'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import { confirmNativeStop } from '../native/confirmStop'
import { replayedAt } from '../replay'

const NOTICE_MS = 12_000

interface SwitchSuggestion {
  profileId: string
  profileName: string
  groupName: string
  proxyId: string
  proxyName: string
  nextProxyId: string
  nextProxyName: string
}

const viewProfile = (profileId: string) => ({
  type: 'navigate' as const, label: '查看实例', path: `/browser/detail/${encodeURIComponent(profileId)}`,
})

/**
 * 代理有变化、会影响实例出口时通知用户，不管当前停在哪个页面。
 * 测速失败只提醒，由用户点按钮决定是否重启正在用的浏览器。
 */
export function ProxyNotices() {
  const [suggestions, setSuggestions] = useState<SwitchSuggestion[]>([])
  const [switching, setSwitching] = useState('')

  useEffect(() => {
    if (!(window as any).runtime?.EventsOn) return
    const remove = (match: (item: SwitchSuggestion) => boolean) =>
      setSuggestions(items => items.some(match) ? items.filter(item => !match(item)) : items)
    const offs = [
      EventsOn('proxy:sources:refreshed', (data: { sourceId?: string; profileNotices?: string[] }) => {
        const notices = data?.profileNotices || []
        if (notices.length === 0) return
        toast.warning(notices.join('\n'), NOTICE_MS, {
          title: `订阅刷新后，${notices.length} 个实例的代理有变化`,
          source: 'runtime',
          dedupeKey: `proxy:sources:refreshed:${data.sourceId}`,
          persistent: true,
          action: { type: 'navigate', label: '查看实例', path: '/browser/list' },
        })
      }),
      EventsOn('proxy:virtual-group:switch-suggested', (data: SwitchSuggestion) => {
        const message = `「${data.profileName}」正在用的节点「${data.proxyName}」测速失败`
        const options = {
          title: '代理节点可能坏了', source: 'runtime' as const, persistent: true,
          dedupeKey: `proxy:switch-suggested:${data.profileId}`, action: viewProfile(data.profileId),
        }
        if (!data.nextProxyId) {
          toast.warning(`${message}，虚拟分组「${data.groupName}」里没有其他可用节点`, NOTICE_MS, options)
          return
        }
        useNotificationStore.getState().addNotification({ type: 'warning', message: `${message}，可以切换到「${data.nextProxyName}」`, ...options })
        // 以前的建议可能已经不适用，还有效的在下面单独查。
        if (replayedAt() === null) setSuggestions(items => [...items.filter(item => item.profileId !== data.profileId), data])
      }),
      EventsOn('proxy:virtual-group:failover', (data: { profileId: string; profileName: string; fromProxyName: string; toProxyName: string; trigger: string }) => {
        remove(item => item.profileId === data.profileId)
        const message = `「${data.profileName}」已从「${data.fromProxyName}」切换到「${data.toProxyName}」并重启`
        if (data.trigger === 'user') {
          toast.success(message)
          return
        }
        toast.warning(message, NOTICE_MS, {
          title: '代理连接器崩溃，已自动切换', source: 'runtime', persistent: true,
          dedupeKey: `proxy:failover:${data.profileId}`, action: viewProfile(data.profileId),
        })
      }),
      // 节点恢复了，或者实例已经停了，就不用再问。
      EventsOn('proxy:virtual-group:health', (data: { proxyId?: string; state?: string }) => {
        if (data?.state === 'healthy') remove(item => item.proxyId === data.proxyId)
      }),
      EventsOn('browser:instance:stopped', (profileId: string) => remove(item => item.profileId === profileId)),
    ]
    BrowserProxySwitchSuggestions()
      .then(waiting => setSuggestions(items => [...(waiting as SwitchSuggestion[]).filter(item => !items.some(other => other.profileId === item.profileId)), ...items]))
      .catch(() => undefined)
    return () => offs.forEach(off => off?.())
  }, [])

  const dismiss = (profileId: string) => setSuggestions(items => items.filter(item => item.profileId !== profileId))

  const handleSwitch = async (item: SwitchSuggestion) => {
    setSwitching(item.profileId)
    try {
      if (!(await confirmNativeStop(item.profileId))) return // 平时使用的浏览器会整个关掉，先问
      await BrowserProxySwitchAndRestart(item.profileId, item.proxyId)
    } catch (error) {
      toast.error(`「${item.profileName}」切换失败：${error instanceof Error ? error.message : String(error)}`)
    } finally {
      setSwitching('')
      dismiss(item.profileId)
    }
  }

  if (suggestions.length === 0) return null
  return (
    <div className="fixed bottom-4 right-4 z-[9990] flex max-h-[60vh] w-[min(380px,calc(100vw-2rem))] flex-col gap-3 overflow-y-auto">
      {suggestions.map(item => (
        <div key={item.profileId} role="alert" className="rounded-lg border border-[var(--color-border-default)] bg-[var(--color-bg-surface)] p-4 shadow-lg">
          <p className="text-sm leading-6 text-[var(--color-text-primary)]">
            「{item.profileName}」正在用的节点「{item.proxyName}」测速失败，可以换成「{item.nextProxyName}」。
          </p>
          <p className="mt-1 text-xs leading-5 text-[var(--color-text-muted)]">切换要重启这个实例，网页里没保存的内容会丢失。</p>
          <div className="mt-3 flex justify-end gap-2">
            <Button size="sm" variant="secondary" disabled={switching === item.profileId} onClick={() => { dismiss(item.profileId); void BrowserProxySwitchDismiss(item.profileId) }}>先不切换</Button>
            <Button size="sm" loading={switching === item.profileId} disabled={switching !== ''} onClick={() => { void handleSwitch(item) }}>切换并重启</Button>
          </div>
        </div>
      ))}
    </div>
  )
}
