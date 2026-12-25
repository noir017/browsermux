import { Switch } from '../../shared/components'

interface ControlSwitchProps {
  checked: boolean
  supported: boolean
  onChange: (checked: boolean) => void
}

export function ControlSwitch({ checked, supported, onChange }: ControlSwitchProps) {
  return (
    <div>
      <div className="flex items-center gap-2 text-sm text-[var(--color-text-primary)]">
        <Switch checked={checked} onChange={onChange} disabled={!supported && !checked} aria-label="允许 agent 控制" />
        允许 agent 控制
      </div>
      <p className="mt-1 text-xs leading-5 text-[var(--color-text-muted)]">
        {supported
          ? '默认关闭。打开后，浏览器运行期间，这台电脑上的任何程序都能操作它，包括里面登录的所有账号。'
          : '当前系统不支持，目前只支持 Linux。'}
      </p>
    </div>
  )
}
