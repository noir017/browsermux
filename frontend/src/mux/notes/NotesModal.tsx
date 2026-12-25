import { useEffect, useState } from 'react'
import { Button, Modal } from '../../shared/components'
import { EventsOn } from '../../wailsjs/runtime/runtime'

interface Notes {
  title: string
  notes: string[]
}

// 操作完成后需要用户留意的事。由后端发事件，备份、恢复有好几个入口，不用各自处理。
export function NotesModal() {
  const [open, setOpen] = useState(false)
  const [current, setCurrent] = useState<Notes | null>(null)

  useEffect(() => {
    try {
      return EventsOn('mux:notes', (next: Notes) => {
        if (!next?.notes?.length) return
        setCurrent(next)
        setOpen(true)
      })
    } catch {
      return undefined
    }
  }, [])

  if (!current) return null

  const close = () => setOpen(false)

  return (
    <Modal open={open} onClose={close} title={`${current.title}，请留意`} width="560px" footer={<Button onClick={close}>知道了</Button>}>
      <div className="space-y-3 text-sm leading-6 text-[var(--color-text-secondary)]">
        {current.notes.map(note => <p key={note} className="select-text break-words">{note}</p>)}
      </div>
    </Modal>
  )
}
