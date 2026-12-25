import { createStore } from '../store'
import { fetchCoreCapabilities, fetchKernelOptions, type CoreCapabilities, type KernelOption } from './api'

const options = createStore<KernelOption[]>(fetchKernelOptions, [])
const capabilities = createStore<CoreCapabilities[]>(fetchCoreCapabilities, [])

export const useKernelOptions = options.useStore
export const useCoreCapabilities = capabilities.useStore
export const refreshCoreCapabilities = capabilities.refresh
