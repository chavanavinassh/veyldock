import { useEffect, useRef, useCallback } from 'react'
import { getStoredApiKey } from '@/api/client'
import type { WSMessage } from '@/types'

type Handler = (msg: WSMessage) => void

/**
 * Manages a WebSocket connection to /ws, subscribes to a mailbox address,
 * and calls `onMessage` for every server event. Auto-reconnects on close
 * with exponential back-off (1 s → 2 s → 4 s … capped at 30 s).
 */
export function useWebSocket(
  mailboxAddress: string | undefined,
  onMessage: Handler,
  onDisconnect?: () => void,
  onReconnect?: () => void,
) {
  const wsRef = useRef<WebSocket | null>(null)
  const retryTimer = useRef<ReturnType<typeof setTimeout>>()
  const retryDelay = useRef(1_000)
  const hadDisconnect = useRef(false)

  const handlerRef = useRef<Handler>(onMessage)
  handlerRef.current = onMessage
  const disconnectRef = useRef(onDisconnect)
  disconnectRef.current = onDisconnect
  const reconnectRef = useRef(onReconnect)
  reconnectRef.current = onReconnect

  const connect = useCallback(() => {
    if (!mailboxAddress) return

    const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const apiKey = getStoredApiKey()
    const qs = apiKey ? `?api_key=${encodeURIComponent(apiKey)}` : ''
    const ws = new WebSocket(`${proto}://${window.location.host}/ws${qs}`)
    wsRef.current = ws

    ws.onopen = () => {
      retryDelay.current = 1_000
      ws.send(JSON.stringify({ type: 'subscribe', mailbox: mailboxAddress }))
      if (hadDisconnect.current) {
        hadDisconnect.current = false
        reconnectRef.current?.()
      }
    }

    ws.onmessage = (ev: MessageEvent<string>) => {
      try {
        const msg = JSON.parse(ev.data) as WSMessage
        handlerRef.current(msg)
      } catch {
        // ignore malformed frames
      }
    }

    ws.onclose = () => {
      hadDisconnect.current = true
      disconnectRef.current?.()
      const delay = retryDelay.current
      retryDelay.current = Math.min(retryDelay.current * 2, 30_000)
      retryTimer.current = setTimeout(() => connect(), delay)
    }

    ws.onerror = () => ws.close()
  }, [mailboxAddress])

  useEffect(() => {
    hadDisconnect.current = false
    connect()
    return () => {
      clearTimeout(retryTimer.current)
      const ws = wsRef.current
      if (ws) {
        ws.onclose = null
        ws.close()
      }
    }
  }, [connect])

  return wsRef
}
