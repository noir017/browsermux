import { getBindings } from '../../modules/browser/api/runtime'

export interface NativeUser {
  dir: string
  name: string
  email: string
  profileId: string
}

export interface NativeBrowser {
  id: string
  name: string
  running: boolean
  users: NativeUser[]
}

export interface NativeBrowserList {
  controllable: boolean
  browsers: NativeBrowser[]
}

export interface NativeProfile {
  profileId: string
  browser: string
  browserName: string
  userDir: string
  allowControl: boolean
}

export async function fetchNativeBrowsers(): Promise<NativeBrowserList> {
  const bindings: any = await getBindings()
  return (await bindings?.NativeBrowsers?.()) || { controllable: false, browsers: [] }
}

export async function fetchNativeProfiles(): Promise<NativeProfile[]> {
  const bindings: any = await getBindings()
  return (await bindings?.NativeProfiles?.()) || []
}

export async function fetchNativeClosedOnQuit(): Promise<string[]> {
  const bindings: any = await getBindings()
  return (await bindings?.NativeClosedOnQuit?.()) || []
}

export async function createNativeProfile(browser: string, userDir: string, allowControl: boolean): Promise<void> {
  const bindings: any = await getBindings()
  await bindings.NativeProfileCreate(browser, userDir, allowControl)
}

export async function setNativeControl(profileId: string, allowControl: boolean): Promise<void> {
  const bindings: any = await getBindings()
  await bindings.NativeProfileSetControl(profileId, allowControl)
}
