// A user's own computer paired via the `mochy` CLI. Field names mirror
// the backend JSON (snake_case), like the container-inspector types.
export interface UserMachine {
  id: string
  name: string
  os: string
  arch: string
  hostname: string
  fingerprint: string
  client_version: string
  online: boolean
  // Whether the connected client can send model requests for a provider;
  // only known while online. Older backends omit it.
  supports_model_requests?: boolean
  created_at: string
  last_seen_at: string | null
}

export interface MachineListResponse {
  machines: UserMachine[]
}

// What the pairing code resolves to before the user confirms it.
export interface PairPreview {
  code: string
  hostname: string
  os: string
  arch: string
  fingerprint: string
  client_version: string
  expires_at: string
}

export interface PairConfirmResponse {
  status: string
}

export interface SessionMachineResponse {
  machine_id: string
}
