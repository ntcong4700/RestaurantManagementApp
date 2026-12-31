import { useSyncExternalStore } from 'react'
import { getGrant, subscribe } from './api'

export const useUser = () => useSyncExternalStore(subscribe, getGrant)?.user
