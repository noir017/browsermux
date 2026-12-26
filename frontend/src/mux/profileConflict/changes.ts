import type { BrowserProfile } from '../../modules/browser/types'

// 编辑页保存的是整个实例，打开后别处（另一个窗口、MCP、接口）改过的内容会被冲掉，所以保存前先比较。
// 不用 updatedAt：它只精确到秒，启动实例、刷新订阅时也可能变。

const EDITABLE: Array<[label: string, value: (profile: BrowserProfile) => unknown]> = [
  ['配置名称', p => p.profileName],
  ['数据目录', p => p.userDataDir],
  // 空和 default 都表示用默认内核，第一次启动时会从空变成 default。
  ['内核', p => (/^default$/i.test(p.coreId) ? '' : p.coreId)],
  ['历史标签', p => p.restoreLastSession],
  ['指纹参数', p => p.fingerprintArgs],
  // 动态代理每次启动都可能换节点，不算被改过。
  ['代理', p => (p.proxyMode === 'dynamic' ? [p.proxyMode, p.proxyGroupName] : [p.proxyMode, p.proxyId, p.proxyConfig])],
  ['最大内存', p => p.memoryLimitMb],
  ['启动参数', p => p.launchArgs],
  ['标签', p => p.tags],
  ['关键字', p => p.keywords],
  ['分组', p => p.groupId],
]

/** 返回两个版本之间哪几项不同。 */
export function changedFields(before: BrowserProfile, now: BrowserProfile): string[] {
  const text = (value: unknown) => JSON.stringify(value ?? null)
  return EDITABLE.filter(([, value]) => text(value(before)) !== text(value(now))).map(([label]) => label)
}
