import { useEffect, useState } from 'react'
import { Badge, toast } from '../../shared/components'
import { checkCore, changeCoreKernel } from './api'
import { refreshCoreCapabilities, useCoreCapabilities, useKernelOptions } from './useKernels'

// 刚添加的内核会在后台自动检测，几秒后就有结果。
const AUTO_REFRESH_MS = 4000
const AUTO_REFRESH_TIMES = 3

interface KernelCellProps {
  name: string
  coreId: string
  kernel?: string
  onChanged?: () => unknown
}

export function KernelCell({ name, coreId, kernel, onChanged }: KernelCellProps) {
  const kernels = useKernelOptions()
  const report = useCoreCapabilities().find(item => item.coreId === coreId)
  const [checking, setChecking] = useState(false)
  const [changing, setChanging] = useState(false)
  const checked = Boolean(report?.checked)

  useEffect(() => {
    if (checked) return
    let times = 0
    const timer = setInterval(() => {
      times += 1
      if (times >= AUTO_REFRESH_TIMES) clearInterval(timer)
      void refreshCoreCapabilities()
    }, AUTO_REFRESH_MS)
    return () => clearInterval(timer)
  }, [checked])

  const handleCheck = async () => {
    setChecking(true)
    try {
      await checkCore(coreId)
      await refreshCoreCapabilities()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error))
    } finally {
      setChecking(false)
    }
  }

  const handleChangeKernel = async (next: string) => {
    setChanging(true)
    try {
      await changeCoreKernel(coreId, next)
      await Promise.all([refreshCoreCapabilities(), onChanged?.()])
      toast.success(`内核类型已改为 ${labelOf(next)}`)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error))
    } finally {
      setChanging(false)
    }
  }

  const labelOf = (value?: string) => kernels.find(item => item.value === value)?.label || value || '-'
  const suggest = report?.suggestKernel
  const results = report?.results || []
  const namesOf = (status: string) => results.filter(item => item.status === status).map(item => item.label).join('、')
  const unsupported = namesOf('unsupported')
  const failed = namesOf('failed')
  const summary = !checked
    ? '还没有检测'
    : [unsupported && `不支持：${unsupported}`, failed && `没测出来：${failed}`].filter(Boolean).join('；') || '功能都支持'

  return (
    <div className="space-y-1">
      <div className="flex flex-wrap items-center gap-2">
        <span>{name}</span>
        <Badge variant="default">{labelOf(kernel)}</Badge>
      </div>
      <div
        className="text-xs text-[var(--color-text-muted)] leading-5"
        title={results.filter(item => item.detail).map(item => `${item.label}：${item.detail}`).join('\n')}
      >
        {checking ? '检测中…' : summary}
        <button
          type="button"
          className="ml-1 text-[var(--color-primary)] hover:underline disabled:opacity-50"
          disabled={checking}
          onClick={e => { e.stopPropagation(); void handleCheck() }}
        >
          {checked ? '重新检测' : '检测'}
        </button>
      </div>
      {report?.fingerprintNote && (
        <div className="text-xs text-[var(--color-warning)] leading-5">
          {report.fingerprintNote}
          {suggest && (
            <button
              type="button"
              className="ml-1 text-[var(--color-primary)] hover:underline disabled:opacity-50"
              disabled={changing}
              onClick={e => { e.stopPropagation(); void handleChangeKernel(suggest) }}
            >
              改为{labelOf(suggest)}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
