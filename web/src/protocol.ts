// Mirrors internal/protocol/protocol.go (same JSON field names).
export interface Fault {
  code: string
  description: string
  status: string
}

export interface Component {
  id: string
  name: string
  version: string
  faults: Fault[]
}

export interface Message {
  type: string
  code?: string
  expires_at?: string
  technician?: string
  vin?: string
  token?: string
  id?: string
  method?: string
  path?: string
  interval_ms?: number
  ts?: string
  status?: number
  body?: unknown
  components?: Component[]
  reason?: string
  error?: string
}
