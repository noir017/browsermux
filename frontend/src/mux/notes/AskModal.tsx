import { useEffect, useRef, useState } from 'react'
import { ConfirmModal } from '../../shared/components'
import { getBindings } from '../../modules/browser/api/runtime'
import { EventsOn } from '../../wailsjs/runtime/runtime'

interface Question {
  id: string
  title: string
  content: string[]
  confirmText: string
}

// 操作进行到一半时后端发起的提问，例如导入备份前要关掉正在运行的实例。
export function AskModal() {
  const [question, setQuestion] = useState<Question | null>(null)
  const [open, setOpen] = useState(false)
  const pending = useRef('')

  const answer = async (confirmed: boolean) => {
    const id = pending.current
    pending.current = ''
    setOpen(false)
    if (!id) return
    const bindings: any = await getBindings()
    await bindings?.AnswerQuestion?.(id, confirmed)?.catch?.(() => undefined)
  }

  useEffect(() => {
    try {
      const offAsk = EventsOn('mux:confirm', (next: Question) => {
        pending.current = next.id
        setQuestion(next)
        setOpen(true)
      })
      const offDone = EventsOn('mux:confirm:done', (id: string) => {
        if (pending.current !== id) return
        pending.current = ''
        setOpen(false)
      })
      return () => {
        offAsk?.()
        offDone?.()
      }
    } catch {
      return undefined
    }
  }, [])

  return (
    <ConfirmModal
      open={open}
      onClose={() => { void answer(false) }}
      onConfirmStart={() => { void answer(true) }}
      onConfirm={() => undefined}
      title={question?.title}
      content={
        <ul className="list-disc space-y-1 pl-5">
          {question?.content.map(line => <li key={line} className="break-words">{line}</li>)}
        </ul>
      }
      confirmText={question?.confirmText}
      danger
    />
  )
}
