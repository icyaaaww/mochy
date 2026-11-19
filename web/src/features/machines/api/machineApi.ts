import type {
  MachineListResponse,
  PairConfirmResponse,
  PairPreview,
  SessionMachineResponse,
  UserMachine,
} from '../types'
import { chatApiClient } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'

const PAIR_CODE_LENGTH = 8

// Users may type the code lowercase, with spaces, or without the dash. Strip
// everything but letters/digits and re-insert the dash: "abcd efgh" → "ABCD-EFGH".
export const normalizePairCode = (input: string): string => {
  const raw = input.toUpperCase().replace(/[^A-Z0-9]/g, '')
  if (raw.length !== PAIR_CODE_LENGTH) return raw
  return `${raw.slice(0, 4)}-${raw.slice(4)}`
}

export const isValidPairCode = (input: string): boolean =>
  /^[A-Z0-9]{4}-[A-Z0-9]{4}$/.test(normalizePairCode(input))

export const fetchMachines = async (): Promise<UserMachine[]> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<MachineListResponse>('/api/v1/machines', {
        signal,
      })
      return response.data?.machines ?? []
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}

export const renameMachine = async (id: string, name: string): Promise<UserMachine> => {
  const response = await chatApiClient.patch<UserMachine>(
    `/api/v1/machines/${encodeURIComponent(id)}`,
    { name }
  )
  return response.data
}

export const revokeMachine = async (id: string): Promise<void> => {
  await chatApiClient.delete(`/api/v1/machines/${encodeURIComponent(id)}`)
}

export const fetchPairPreview = async (code: string): Promise<PairPreview> => {
  const response = await chatApiClient.get<PairPreview>(
    `/api/v1/machines/pair/${encodeURIComponent(normalizePairCode(code))}`
  )
  return response.data
}

export const confirmPair = async (code: string, name: string): Promise<PairConfirmResponse> => {
  const response = await chatApiClient.post<PairConfirmResponse>('/api/v1/machines/pair/confirm', {
    code: normalizePairCode(code),
    name,
  })
  return response.data
}

// Where this deployment's users download the client (a release folder with
// the binaries, SHA256SUMS and install scripts).
export const fetchDownloadURL = async (): Promise<string> => {
  const response = await chatApiClient.get<{ download_url: string }>('/api/v1/machines/install')
  return response.data?.download_url ?? ''
}

// The token comes from the link mochy opened (?pair=); it names the
// same pending pairing as the code, without anything to type.
export const fetchPairPreviewByToken = async (token: string): Promise<PairPreview> => {
  const response = await chatApiClient.get<PairPreview>('/api/v1/machines/pair', {
    params: { token },
  })
  return response.data
}

export const confirmPairByToken = async (
  token: string,
  name: string
): Promise<PairConfirmResponse> => {
  const response = await chatApiClient.post<PairConfirmResponse>('/api/v1/machines/pair/confirm', {
    token,
    name,
  })
  return response.data
}

// "" means no machine is mounted to this conversation.
export const fetchSessionMachine = async (threadId: string): Promise<string> => {
  const response = await chatApiClient.get<SessionMachineResponse>(
    `/api/v1/sessions/${encodeURIComponent(threadId)}/machine`
  )
  return response.data?.machine_id ?? ''
}

// Mounts (machineId) or unmounts ("") right away, even during a running reply.
// Returns the mount the server now holds; 403 when the device may not be used.
export const putSessionMachine = async (threadId: string, machineId: string): Promise<string> =>
  requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.put<SessionMachineResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/machine`,
        { machine_id: machineId },
        { signal }
      )
      return response.data?.machine_id ?? ''
    },
    // Not idempotent across a concurrent change from another tab; never retry.
    { retryCount: 0, timeoutMs: 10000 }
  )
