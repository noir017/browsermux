import { useEffect, useState } from 'react'
import { Button, Card, FormItem, Input, Switch, toast } from '../../shared/components'
import { getBindings } from '../../modules/browser/api/runtime'

interface WebSettings {
  enabled: boolean
  listen: string
  hasPassword: boolean
  locked: boolean
}

const MIN_PASSWORD_LENGTH = 8

// 只有在网页里打开时才有，由注入脚本提供。
const logout = (window as { muxLogout?: () => Promise<void> }).muxLogout

function isLocalOnly(listen: string): boolean {
  return /^(127\.|localhost:|\[::1\])/.test(listen.trim())
}

export function WebSettingsCard() {
  const [saved, setSaved] = useState<WebSettings | null>(null)
  const [enabled, setEnabled] = useState(false)
  const [listen, setListen] = useState('')
  const [password, setPassword] = useState('')
  const [saving, setSaving] = useState(false)

  const apply = (settings: WebSettings) => {
    setSaved(settings)
    setEnabled(settings.enabled)
    setListen(settings.listen)
    setPassword('')
  }

  useEffect(() => {
    void getBindings()
      .then((bindings: any) => bindings?.GetWebUISettings?.())
      .then(settings => { if (settings) apply(settings) })
      .catch(() => undefined)
  }, [])

  if (!saved) return null

  const needsPassword = enabled && !saved.hasPassword && !password
  const passwordTooShort = password !== '' && password.length < MIN_PASSWORD_LENGTH
  const changed = enabled !== saved.enabled || listen.trim() !== saved.listen || password !== ''

  const handleSave = async () => {
    setSaving(true)
    try {
      const bindings: any = await getBindings()
      apply(await bindings.SaveWebUISettings(enabled, listen.trim(), password))
      toast.success('已保存')
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card title="网页管理页">
      <div className="space-y-4">
        <div className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <p className="text-sm font-medium text-[var(--color-text-primary)]">在浏览器里打开这个界面</p>
            <p className="mt-1 text-xs text-[var(--color-text-muted)] leading-5">
              登录后可以使用全部功能，包括运行脚本，等于完全控制这个程序。请使用强密码。
            </p>
          </div>
          <Switch checked={enabled} onChange={setEnabled} disabled={saved.locked} />
        </div>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <FormItem label="监听地址">
            <Input value={listen} onChange={e => setListen(e.target.value)} placeholder="127.0.0.1:19880" disabled={saved.locked} />
            {saved.locked && (
              <p className="mt-1 text-xs text-[var(--color-text-muted)] leading-5">由启动参数或环境变量设置，这里只能修改密码。</p>
            )}
            {!saved.locked && !isLocalOnly(listen) && (
              <p className="mt-1 text-xs text-amber-600 leading-5">
                其他机器也能访问，而且密码以明文传输。建议只监听 127.0.0.1，再用 HTTPS 反向代理对外提供。
              </p>
            )}
          </FormItem>
          <FormItem label={saved.hasPassword ? '新密码' : '密码'}>
            <Input
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={e => setPassword(e.target.value)}
              placeholder={saved.hasPassword ? '不修改就留空' : `至少 ${MIN_PASSWORD_LENGTH} 个字符`}
            />
            {passwordTooShort && <p className="mt-1 text-xs text-red-500">至少需要 {MIN_PASSWORD_LENGTH} 个字符</p>}
          </FormItem>
        </div>
        <div className="flex flex-wrap justify-end gap-2">
          {logout && <Button variant="secondary" onClick={() => { void logout() }}>退出登录</Button>}
          <Button onClick={() => { void handleSave() }} loading={saving} disabled={!changed || needsPassword || passwordTooShort}>
            保存
          </Button>
        </div>
      </div>
    </Card>
  )
}
