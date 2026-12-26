import { useEffect, useRef, useState } from 'react'
import { Button, Modal, Progress } from '../../shared/components'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import { setDataDirPrompt, toError, type DataDirMode, type DataDirQuestion, type DataDirResult } from './ask'

function formatBytes(bytes: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value.toFixed(unit === 0 || value >= 100 ? 0 : 1)} ${units[unit]}`
}

const TEXT = {
  root: {
    title: '现有实例的数据怎么处理？',
    intro: (count: number) => `有 ${count} 个实例的数据在原来的目录里（包括回收站）。`,
    keep: '只对新实例生效',
    keepHint: '现有实例继续用原来的目录，新建的实例用新目录。以后彻底删除这些实例时，原来的数据目录会留下，要自己删。',
  },
  profile: {
    title: '这个实例的数据怎么处理？',
    intro: () => '实例的登录状态、书签等数据在原来的目录里。',
    keep: '不搬，直接用新目录',
    keepHint: '实例改用新目录里的数据，新目录是空的就等于全新的浏览器。原来的数据留在原处，改回目录就能恢复。',
  },
}

function Path({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex gap-2">
      <span className="shrink-0 text-[var(--color-text-muted)]">{label}</span>
      <span className="select-text break-all font-mono text-xs leading-6 text-[var(--color-text-primary)]">{value}</span>
    </div>
  )
}

export function DataDirModal() {
  const [open, setOpen] = useState(false)
  const [question, setQuestion] = useState<DataDirQuestion | null>(null)
  const [running, setRunning] = useState<DataDirMode | null>(null)
  const [percent, setPercent] = useState(0)
  const [result, setResult] = useState<DataDirResult | null>(null)
  const settled = useRef<{ resolve: () => void; reject: (error: Error) => void } | null>(null)

  const finish = (error?: Error) => {
    const pending = settled.current
    settled.current = null
    setOpen(false)
    if (error) pending?.reject(error)
    else pending?.resolve()
  }

  useEffect(() => {
    setDataDirPrompt(next => new Promise((resolve, reject) => {
      settled.current?.reject(new Error('已取消，没有改动'))
      settled.current = { resolve, reject }
      setQuestion(next)
      setRunning(null)
      setPercent(0)
      setResult(null)
      setOpen(true)
    }))
    return () => setDataDirPrompt(null)
  }, [])

  useEffect(() => {
    if (running !== 'move') return
    try {
      return EventsOn('data-dir:progress', (progress: { done: number; total: number }) => {
        setPercent(progress.total > 0 ? Math.floor(progress.done * 100 / progress.total) : 100)
      })
    } catch {
      return undefined
    }
  }, [running])

  if (!question) return null

  const { plan } = question
  const text = TEXT[question.kind]

  const run = async (mode: DataDirMode) => {
    setRunning(mode)
    try {
      const done = await question.apply(mode)
      if (question.kind === 'root' && mode === 'move' && done) setResult(done)
      else finish()
    } catch (error) {
      finish(toError(error))
    } finally {
      setRunning(null)
    }
  }

  if (result) {
    return (
      <Modal open={open} onClose={() => finish()} title="数据已经搬好" width="560px" footer={<Button onClick={() => finish()}>知道了</Button>}>
        <div className="space-y-2 text-sm leading-6 text-[var(--color-text-secondary)]">
          <p>{result.moved} 个实例已经改用新目录。原来的目录没有删：</p>
          <Path label="" value={result.oldRoot} />
          {result.stay.length > 0
            ? <p>其中「{result.stay.join('」「')}」填的是完整路径，仍然在用它，请不要整个删掉。</p>
            : <p>打开实例确认没有问题后，可以自己删掉里面这些实例的目录。程序的数据库也可能在这里，请不要整个删掉。</p>}
        </div>
      </Modal>
    )
  }

  return (
    <Modal
      open={open}
      onClose={() => { if (!running) finish(new Error('已取消，没有改动')) }}
      closable={!running}
      title={text.title}
      width="560px"
      footer={
        <>
          <Button variant="secondary" onClick={() => finish(new Error('已取消，没有改动'))} disabled={running !== null}>取消</Button>
          <Button variant="secondary" onClick={() => { void run('keep') }} loading={running === 'keep'} disabled={running !== null}>{text.keep}</Button>
          <Button onClick={() => { void run('move') }} loading={running === 'move'} disabled={running !== null || plan.moveBlocked !== ''}>搬过去</Button>
        </>
      }
    >
      <div className="space-y-3 text-sm leading-6 text-[var(--color-text-secondary)]">
        <p>{text.intro(plan.instances)}</p>
        <div>
          <Path label="原来" value={plan.from} />
          <Path label="新的" value={plan.to} />
        </div>
        <p>
          <span className="font-medium text-[var(--color-text-primary)]">搬过去：</span>
          {plan.moveBlocked
            ? `现在不能搬。${plan.moveBlocked}。`
            : `复制 ${formatBytes(plan.bytes)} 到新目录，核对无误后才切换，中途失败会退回。原来的目录不会删。`}
        </p>
        <p>
          <span className="font-medium text-[var(--color-text-primary)]">{text.keep}：</span>
          {text.keepHint}
        </p>
        {running === 'move' && (
          <div className="space-y-1">
            <Progress percent={percent} />
            <p>正在复制并核对，请不要关闭程序。期间不能启动实例。</p>
          </div>
        )}
      </div>
    </Modal>
  )
}
