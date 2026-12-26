const PREVIEW = 3

interface Outcome {
  deleted: string[]
  /** 有没删掉的时候，要显示给用户的说明。 */
  problem: string
}

/** 逐个删除，有一个失败也接着删后面的，最后说清楚删了几个、哪个为什么没删。 */
export async function deleteEach(ids: string[], nameOf: (id: string) => string, remove: (id: string) => Promise<unknown>): Promise<Outcome> {
  const deleted: string[] = []
  const failures: string[] = []
  for (const id of ids) {
    try {
      await remove(id)
      deleted.push(id)
    } catch (error) {
      const reason = (error as { message?: string } | null)?.message || String(error || '删除失败')
      failures.push(ids.length > 1 ? `${nameOf(id)}：${reason}` : reason)
    }
  }
  if (failures.length === 0) return { deleted, problem: '' }
  if (ids.length === 1) return { deleted, problem: failures[0] }
  const more = failures.length > PREVIEW ? `\n另有 ${failures.length - PREVIEW} 个没有删除。` : ''
  return { deleted, problem: `删除了 ${deleted.length} 个，${failures.length} 个没有删除：\n${failures.slice(0, PREVIEW).join('\n')}${more}` }
}
