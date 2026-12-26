// 手机上放不下桌面的布局，默认值不同。宽屏、窄屏分开记，互不影响。

const SMALL_SCREEN_PX = 768

const isSmallScreen = () => window.innerWidth < SMALL_SCREEN_PX
const storageKey = (key: string) => (isSmallScreen() ? `${key}:small` : key)

export function loadLayout(key: string, wide: string, small: string): string {
  return localStorage.getItem(storageKey(key)) || (isSmallScreen() ? small : wide)
}

export function saveLayout(key: string, value: string) {
  localStorage.setItem(storageKey(key), value)
}
