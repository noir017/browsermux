import type { BrowserProfile } from '../../modules/browser/types'
import { createStore } from '../store'
import { fetchNativeProfiles, type NativeProfile } from './api'

const profiles = createStore<NativeProfile[]>(fetchNativeProfiles, [])

export const useNativeProfiles = profiles.useStore
export const refreshNativeProfiles = profiles.refresh

export function nativeProfileOf(profileId?: string): NativeProfile | undefined {
  return profiles.current().find(item => item.profileId === profileId)
}

export function nativeLabelOf(profileId: string): string {
  const native = nativeProfileOf(profileId)
  return native ? `${native.browserName}（原生）` : ''
}

// 没有允许控制的原生实例不会有调试接口，打开后就算就绪。
export function isProfileReady(profile: Pick<BrowserProfile, 'profileId' | 'debugReady'>): boolean {
  return profile.debugReady || nativeProfileOf(profile.profileId)?.allowControl === false
}
