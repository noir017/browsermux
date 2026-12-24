import type { BrowserCore } from '../../modules/browser/types'

// 编辑内核表单里由 BrowserMux 增加的字段。
export interface KernelForm {
  coreBackend?: string
  coreEnv?: string
}

export function kernelFormOf(core: BrowserCore): KernelForm {
  return { coreBackend: core.coreBackend || '', coreEnv: (core.coreEnv || []).join('\n') }
}

export function kernelInputOf(form: KernelForm): Pick<BrowserCore, 'coreBackend' | 'coreEnv'> {
  return {
    coreBackend: form.coreBackend || '',
    coreEnv: (form.coreEnv || '').split('\n').map(line => line.trim()).filter(line => line && !line.startsWith('#')),
  }
}
