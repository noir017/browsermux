import { useState } from 'react'
import { MonitorSmartphone } from 'lucide-react'
import { Badge, Button, Modal, toast } from '../../shared/components'
import { createNativeProfile, fetchNativeBrowsers, type NativeBrowserList } from './api'
import { ControlSwitch } from './ControlSwitch'
import { refreshNativeProfiles } from './useNative'

export function NativeBrowserButton({ onAdded }: { onAdded: () => void }) {
  const [list, setList] = useState<NativeBrowserList | null>(null)
  const [open, setOpen] = useState(false)
  const [allowControl, setAllowControl] = useState(false)
  const [busy, setBusy] = useState('')

  const load = async () => {
    try {
      setList(await fetchNativeBrowsers())
    } catch (error) {
      setList({ controllable: false, browsers: [] })
      toast.error(error instanceof Error ? error.message : String(error))
    }
  }

  const handleOpen = () => {
    setAllowControl(false)
    setList(null)
    setOpen(true)
    void load()
  }

  const handleAdd = async (browser: string, dir: string) => {
    setBusy(`${browser}/${dir}`)
    try {
      await createNativeProfile(browser, dir, allowControl)
      await Promise.all([refreshNativeProfiles(), load()])
      toast.success('已添加')
      onAdded()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error))
    } finally {
      setBusy('')
    }
  }

  return (
    <>
      <Button variant="secondary" size="sm" onClick={handleOpen}>
        <MonitorSmartphone className="w-4 h-4" />本机浏览器
      </Button>
      <Modal open={open} onClose={() => setOpen(false)} title="添加本机浏览器" width="560px">
        <div className="space-y-4">
          <p className="text-sm leading-6 text-[var(--color-text-secondary)]">
            直接使用浏览器原来的数据，和平时打开一样，登录状态、书签都在。不改指纹，默认不走代理，需要的话添加后在配置页里选。
          </p>
          {list && list.browsers.length > 0 && (
            <ControlSwitch checked={allowControl} supported={list.controllable} onChange={setAllowControl} />
          )}
          {!list && <p className="text-sm text-[var(--color-text-muted)]">正在查找…</p>}
          {list?.browsers.length === 0 && (
            <p className="text-sm text-[var(--color-text-muted)]">没有找到 Chrome、Edge、Brave 或 Chromium，也可能是装了还没打开过。</p>
          )}
          {list?.browsers.map(browser => (
            <div key={browser.id} className="rounded-lg border border-[var(--color-border-default)]">
              <div className="flex items-center gap-2 border-b border-[var(--color-border-muted)] px-3 py-2 text-sm font-medium text-[var(--color-text-primary)]">
                {browser.name}
                {browser.running && <Badge variant="info">正开着</Badge>}
              </div>
              {browser.users.map(user => (
                <div key={user.dir} className="flex items-center gap-3 px-3 py-2">
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm text-[var(--color-text-primary)]">{user.name || user.dir}</div>
                    <div className="truncate text-xs text-[var(--color-text-muted)]">{user.email || user.dir}</div>
                  </div>
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={Boolean(user.profileId) || busy !== ''}
                    loading={busy === `${browser.id}/${user.dir}`}
                    onClick={() => { void handleAdd(browser.id, user.dir) }}
                  >
                    {user.profileId ? '已添加' : '添加'}
                  </Button>
                </div>
              ))}
            </div>
          ))}
        </div>
      </Modal>
    </>
  )
}
