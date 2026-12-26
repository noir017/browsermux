import { create } from 'zustand'
import { loadLayout, saveLayout } from '../mux/smallScreen'

interface LayoutState {
  sidebarCollapsed: boolean
  appUpdateAvailable: boolean
  toggleSidebar: () => void
  setSidebarCollapsed: (collapsed: boolean) => void
  setAppUpdateAvailable: (available: boolean) => void
}

export const useLayoutStore = create<LayoutState>((set) => ({
  sidebarCollapsed: loadLayout('layout:sidebarCollapsed', 'false', 'true') === 'true',
  appUpdateAvailable: false,
  toggleSidebar: () => set((state) => ({ sidebarCollapsed: !state.sidebarCollapsed })),
  setSidebarCollapsed: (collapsed) => set({ sidebarCollapsed: collapsed }),
  setAppUpdateAvailable: (available) => set({ appUpdateAvailable: available })
}))

useLayoutStore.subscribe((state, previous) => {
  if (state.sidebarCollapsed !== previous.sidebarCollapsed) saveLayout('layout:sidebarCollapsed', String(state.sidebarCollapsed))
})

