import { getBindings } from '../../modules/browser/api/runtime'
import { fetchBrowserCores, saveBrowserCore, validateBrowserCorePath } from '../../modules/browser/api/cores'
import type { BrowserCoreValidateResult } from '../../modules/browser/types'

// 内核类型和能力都由后端的描述文件决定，界面里不写任何具体内核的判断。

export interface KernelOption {
  value: string
  label: string
  description: string
  homepage: string
  env: string[]
  envExample: string[]
  builtin: boolean
}

export type KernelCapabilityStatus = 'supported' | 'unsupported' | 'failed' | 'untested'

export interface KernelCapability {
  id: string
  label: string
  status: KernelCapabilityStatus
  detail: string
}

export interface CoreCapabilities {
  coreId: string
  kernel: string
  version: string
  checked: boolean
  checkedAt: string
  results: KernelCapability[]
  // 不为空表示用这个内核的实例没有改指纹，或者还不能确认。
  fingerprintNote?: string
  // 不为空表示类型选错了，应当改成它。
  suggestKernel?: string
}

export async function fetchKernelOptions(): Promise<KernelOption[]> {
  const bindings: any = await getBindings()
  return (await bindings?.BrowserCoreBackendOptions?.()) || []
}

export async function fetchCoreCapabilities(): Promise<CoreCapabilities[]> {
  const bindings: any = await getBindings()
  return (await bindings?.BrowserCoreCapabilityList?.()) || []
}

export async function checkCore(coreId: string): Promise<CoreCapabilities> {
  const bindings: any = await getBindings()
  if (!bindings?.BrowserCoreCheck) throw new Error('当前环境不支持检测内核')
  return bindings.BrowserCoreCheck(coreId)
}

// 只改内核类型，其他设置不变。
export async function changeCoreKernel(coreId: string, kernel: string): Promise<void> {
  const core = (await fetchBrowserCores()).find(item => item.coreId === coreId)
  if (!core) throw new Error('内核不存在，请刷新后重试')
  await saveBrowserCore({ ...core, coreBackend: kernel })
}

// 编辑内核时按尚未保存的类型校验目录；没有选类型时由后端按目录识别。
export async function validateCorePath(corePath: string, kernel?: string): Promise<BrowserCoreValidateResult> {
  const bindings: any = await getBindings()
  if (kernel && bindings?.BrowserCoreValidateForBackend) {
    return (await bindings.BrowserCoreValidateForBackend(corePath, kernel)) || { valid: false, message: '验证失败' }
  }
  return validateBrowserCorePath(corePath)
}
