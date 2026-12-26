import { useRef, useState } from 'react'
import { Button, Modal } from '../../shared/components'
import { fetchBrowserProfiles } from '../../modules/browser/api'
import type { BrowserProfile } from '../../modules/browser/types'
import { changedFields } from './changes'

/**
 * 编辑实例时防止冲掉别处的修改：打开时用 opened 记下内容，保存前用 confirm 检查。
 * reloads 变化时，页面应当重新加载。
 */
export function useProfileConflict() {
  const original = useRef<BrowserProfile | null>(null)
  const answer = useRef<((overwrite: boolean) => void) | null>(null)
  const [fields, setFields] = useState<string[]>([])
  const [open, setOpen] = useState(false)
  const [reloads, setReloads] = useState(0)

  const finish = (overwrite: boolean) => {
    setOpen(false)
    answer.current?.(overwrite)
    answer.current = null
  }
  const confirm = async (profileId: string): Promise<boolean> => {
    const before = original.current
    const now = (await fetchBrowserProfiles()).find(item => item.profileId === profileId)
    const changed = before && now ? changedFields(before, now) : []
    if (changed.length === 0) return true
    setFields(changed)
    setOpen(true)
    return new Promise(resolve => { answer.current = resolve })
  }

  const modal = (
    <Modal
      open={open}
      onClose={() => finish(false)}
      title="这个实例刚被改过"
      width="520px"
      footer={
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="secondary" onClick={() => finish(false)}>继续编辑</Button>
          <Button variant="secondary" onClick={() => { finish(false); setReloads(count => count + 1) }}>放弃我的修改，重新加载</Button>
          <Button variant="danger" onClick={() => finish(true)}>仍然保存，覆盖它</Button>
        </div>
      }
    >
      <p className="text-sm leading-6 text-[var(--color-text-secondary)]">
        打开这一页之后，别处改了它的{fields.join('、')}。直接保存会把那边的修改冲掉。
      </p>
    </Modal>
  )
  return { opened: (profile: BrowserProfile) => { original.current = profile }, confirm, reloads, modal }
}
