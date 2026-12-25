import { toast } from '../../shared/components'
import type { ClashImportURLResult } from '../../modules/browser/api/proxies'

/** 提示拉取到多少节点；有格式不支持的要说清楚，不能悄悄少了。 */
export function showSubscriptionFetched(result?: ClashImportURLResult) {
  const count = Math.max(0, Number(result?.proxyCount || 0))
  const skipped = Object.entries(result?.skipped || {}).filter(([, value]) => value > 0)
  if (skipped.length === 0) {
    toast.success(`URL 获取成功，检测到 ${count} 个代理`)
    return
  }
  const total = skipped.reduce((sum, [, value]) => sum + value, 0)
  const kinds = skipped.map(([kind, value]) => `${kind} ${value} 个`).join('、')
  toast.warning(`检测到 ${count} 个代理，另有 ${total} 个的格式不支持，没有导入（${kinds}）`)
}
