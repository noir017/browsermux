import { useEffect, useState } from 'react'
import { Button, Modal } from '../../shared/components'
import { getBindings } from '../../modules/browser/api/runtime'
import { EventsOn } from '../../wailsjs/runtime/runtime'

// 记下看过的是哪一个库：同一个只提示一次，以后再换掉会重新提示。
const SEEN_KEY = 'mux.databaseReplaced.seen'

interface Notice {
  path: string
  current: string
  replacedAt: string
}

async function fetchNotice(): Promise<Notice | null> {
  const bindings: any = await getBindings()
  const notice: Notice | undefined = await bindings?.DatabaseReplacedNotice?.()
  return notice?.path && localStorage.getItem(SEEN_KEY) !== notice.path ? notice : null
}

export function DatabaseReplacedModal() {
  const [notice, setNotice] = useState<Notice | null>(null)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    const load = () => {
      fetchNotice().then(found => {
        if (!found) return
        setNotice(found)
        setOpen(true)
      }).catch(() => undefined)
    }
    // 界面可能比后端先加载完，这时查不到，等后端就绪后再查一次。
    let off: (() => void) | undefined
    try {
      off = EventsOn('app:ready', load)
    } catch {
      off = undefined
    }
    load()
    return () => off?.()
  }, [])

  if (!notice) return null

  const close = () => {
    localStorage.setItem(SEEN_KEY, notice.path)
    setOpen(false)
  }

  return (
    <Modal open={open} onClose={close} title="原来的数据库打不开，现在用的是空库" width="560px" footer={<Button onClick={close}>知道了</Button>}>
      <div className="space-y-3 text-sm leading-6 text-[var(--color-text-secondary)]">
        <p>
          {new Date(notice.replacedAt).toLocaleString()} 启动时，程序打不开原来的数据库，换成了新建的空库，所以实例、代理和分组都不见了。浏览器的登录数据没有动。
        </p>
        <p>原来的数据库还在，请不要删除：</p>
        <p className="select-text break-all rounded-lg bg-[var(--color-bg-muted)] px-3 py-2 font-mono text-xs text-[var(--color-text-primary)]">{notice.path}</p>
        <p>
          它不一定坏了，旧版本在没有写权限或磁盘写满时也会这样。可以先退出程序，把现在的 <span className="select-text break-all font-mono text-xs">{notice.current}</span> 移到别处，再把上面的文件改回这个名字；旁边有同名加 -wal 的文件时，要跟着一起移、一起改。还是打不开，就到「备份与恢复」导入以前的备份。
        </p>
      </div>
    </Modal>
  )
}
