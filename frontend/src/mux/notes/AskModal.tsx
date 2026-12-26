import { useEffect, useRef, useState } from 'react'
import { ConfirmModal } from '../../shared/components'
import { AnswerQuestion, PendingQuestion } from '../../wailsjs/go/main/App'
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

  const show = (next: Question) => {
    pending.current = next.id
    setQuestion(next)
    setOpen(true)
  }
  // 弹窗后刷新网页，新页面收不到之前的事件；同时有几个问题时，答完一个也要接着问下一个。
  const showPending = () => {
    PendingQuestion().then(next => { if (next.id && !pending.current) show(next) }).catch(() => undefined)
  }

  const answer = async (confirmed: boolean) => {
    const id = pending.current
    pending.current = ''
    setOpen(false)
    if (id) await AnswerQuestion(id, confirmed).catch(() => undefined)
  }

  useEffect(() => {
    try {
      const offAsk = EventsOn('mux:confirm', (next: Question) => { if (!pending.current) show(next) })
      const offDone = EventsOn('mux:confirm:done', (id: string) => {
        if (pending.current === id) {
          pending.current = ''
          setOpen(false)
        }
        showPending()
      })
      showPending()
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
