import { fetchNativeProfiles, type NativeProfile } from './api'

// 停止和重启都会关掉用户平时使用的浏览器，动手前先问。
// 由停止、重启的接口函数调用，这样每个页面的按钮都会问，不用各自处理。

type Ask = (native: NativeProfile) => Promise<boolean>

let ask: Ask | null = null

export function setStopPrompt(prompt: Ask | null) {
  ask = prompt
}

export async function confirmNativeStop(profileId: string): Promise<boolean> {
  const native = (await fetchNativeProfiles()).find(item => item.profileId === profileId)
  return !native || !ask || ask(native)
}
