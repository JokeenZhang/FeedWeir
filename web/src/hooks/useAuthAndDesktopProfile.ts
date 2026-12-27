import { useCallback, useRef, useState } from 'react'
import { isDesktopApp, saveDesktopConfig, type DesktopConfig } from '../platform/bridge'

export interface ConnectionMeta {
  source: 'local' | 'remote'
  latencyMs: number
  profileName: string
}

export interface SwitchSnapshot {
  activeProfileId: string
  connectedUrl: string
  connectionMeta: ConnectionMeta | null
  token: string
}

export function useAuthAndDesktopProfile() {
  const desktopMode = isDesktopApp()
  const [desktopConfig, setDesktopConfig] = useState<DesktopConfig>({ activeProfileId: '', profiles: [] })
  const [connectedUrl, setConnectedUrl] = useState('')
  const [connectionMeta, setConnectionMeta] = useState<ConnectionMeta | null>(null)
  const [switchingServer, setSwitchingServer] = useState(false)
  const [probingServer, setProbingServer] = useState(false)
  const [desktopAuthNotice, setDesktopAuthNotice] = useState('')
  const desktopConfigRef = useRef<DesktopConfig>(desktopConfig)
  desktopConfigRef.current = desktopConfig
  const desktopConnectSeqRef = useRef(0)
  const switchSnapshotRef = useRef<SwitchSnapshot | null>(null)
  const unauthorizedHandlingRef = useRef(false)

  const updateDesktopConfig = useCallback(
    async (updater: (cur: DesktopConfig) => DesktopConfig, persist = true): Promise<DesktopConfig> => {
      const nextCfg = updater(desktopConfigRef.current)
      desktopConfigRef.current = nextCfg
      setDesktopConfig(nextCfg)
      if (persist) {
        await saveDesktopConfig(nextCfg)
      }
      return nextCfg
    },
    [],
  )

  return {
    desktopMode,
    desktopConfig,
    setDesktopConfig,
    desktopConfigRef,
    connectedUrl,
    setConnectedUrl,
    connectionMeta,
    setConnectionMeta,
    switchingServer,
    setSwitchingServer,
    probingServer,
    setProbingServer,
    desktopAuthNotice,
    setDesktopAuthNotice,
    desktopConnectSeqRef,
    switchSnapshotRef,
    unauthorizedHandlingRef,
    updateDesktopConfig,
  }
}
