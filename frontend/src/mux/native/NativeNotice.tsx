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
          这个实例直接使用本机浏览器原来的数据（用户目录 {native.userDir}）。下面只有名称、标签、分组、关键字和代理有用，内核、指纹、插件和启动参数都不起作用。
        </p>
        <p className="text-sm leading-6 text-[var(--color-text-secondary)]">
          选了代理后，从这里打开时整个浏览器都走它，包括同一浏览器的其他用户和局域网地址。从桌面图标打开不走代理。
        </p>
        <ControlSwitch checked={native.allowControl} supported={supported} onChange={checked => { void handleChange(checked) }} />
      </div>
    </Card>
  )
}
