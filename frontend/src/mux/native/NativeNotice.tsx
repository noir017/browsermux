import { useEffect, useState } from 'react'
import { Card, toast } from '../../shared/components'
import { fetchNativeBrowsers, setNativeControl } from './api'
import { ControlSwitch } from './ControlSwitch'
import { refreshNativeProfiles, useNativeProfiles } from './useNative'

export function NativeNotice({ profileId }: { profileId?: string }) {
  const native = useNativeProfiles().find(item => item.profileId === profileId)
  const [supported, setSupported] = useState(false)
  const isNative = Boolean(native)

  useEffect(() => {
    if (isNative) void fetchNativeBrowsers().then(list => setSupported(list.controllable)).catch(() => undefined)
  }, [isNative])

  if (!native) return null

  const handleChange = async (allowControl: boolean) => {
    try {
      await setNativeControl(native.profileId, allowControl)
      await refreshNativeProfiles()
      toast.success('已保存，下次打开时生效')
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error))
    }
  }

  return (
    <Card title={`原生模式：${native.browserName}`}>
      <div className="space-y-3">
        <p className="text-sm leading-6 text-[var(--color-text-secondary)]">
          这个实例直接使用本机浏览器原来的数据（用户目录 {native.userDir}）。下面只有名称、标签、分组和关键字有用，内核、指纹、代理、插件和启动参数都不起作用。
        </p>
        <ControlSwitch checked={native.allowControl} supported={supported} onChange={checked => { void handleChange(checked) }} />
      </div>
    </Card>
  )
}
