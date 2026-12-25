import { getBindings } from '../../modules/browser/api/runtime'

// 改数据目录只改设置的话，实例会打开新的空目录，看起来像数据全没了，所以先问原来的数据怎么办。
// 由保存设置、修改实例的接口函数调用，这样每个入口都会问，不用各自处理。取消或失败时抛出错误，后面不再保存。

export type DataDirMode = 'move' | 'keep'

export interface DataDirPlan {
  from: string
  to: string
  instances: number
  bytes: number
  moveBlocked: string
}

export interface DataDirResult {
  moved: number
  oldRoot: string
  stay: string[]
}

export interface DataDirQuestion {
  kind: 'root' | 'profile'
  plan: DataDirPlan
  apply: (mode: DataDirMode) => Promise<DataDirResult | void>
}

type Prompt = (question: DataDirQuestion) => Promise<void>

let prompt: Prompt | null = null

export function setDataDirPrompt(next: Prompt | null) {
  prompt = next
}

// 后端的错误是字符串，各个页面只认 Error.message。
export function toError(error: unknown): Error {
  return error instanceof Error ? error : new Error(String(error))
}

async function settle(kind: DataDirQuestion['kind'], load: () => Promise<DataDirPlan>, apply: DataDirQuestion['apply']) {
  try {
    const plan = await load()
    if (!plan?.instances) return
    if (!prompt) throw new Error('界面还没有加载完，请稍后再试')
    await prompt({ kind, plan, apply })
  } catch (error) {
    throw toError(error)
  }
}

export async function settleDataRoot(root: string): Promise<void> {
  const bindings: any = await getBindings()
  if (!bindings?.DataRootPlan) return
  await settle('root', () => bindings.DataRootPlan(root), mode => bindings.DataRootChange(root, mode))
}

export async function settleProfileDir(profileId: string, dir: string): Promise<void> {
  const bindings: any = await getBindings()
  if (!bindings?.ProfileDataDirPlan) return
  await settle('profile', () => bindings.ProfileDataDirPlan(profileId, dir), async mode => {
    if (mode === 'move') await bindings.ProfileDataDirMove(profileId, dir)
  })
}
