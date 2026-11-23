import type {
  BranchEnvironmentResponse,
  DefaultMachineResponse,
  HostMachineResponse,
  MachineListResponse,
  PairConfirmResponse,
  PairPreview,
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
      const response = await chatApiClient.get<MachineListResponse>('/api/machines', {
        signal,
      })
      return response.data?.machines ?? []
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}

// Whether other computers can pair here (a server only its own host reaches
// cannot), and this server's own host among the caller's machines.
export const fetchHostMachine = async (): Promise<HostMachineResponse> => {
  const response = await chatApiClient.get<HostMachineResponse>('/api/machines/host')
  return { pairing: response.data?.pairing ?? true, host: response.data?.host ?? null }
}

export const renameMachine = async (id: string, name: string): Promise<UserMachine> => {
  const response = await chatApiClient.patch<UserMachine>(
    `/api/machines/${encodeURIComponent(id)}`,
    { name }
  )
  return response.data
}

export const revokeMachine = async (id: string): Promise<void> => {
  await chatApiClient.delete(`/api/machines/${encodeURIComponent(id)}`)
}

export const fetchPairPreview = async (code: string): Promise<PairPreview> => {
  const response = await chatApiClient.get<PairPreview>(
    `/api/machines/pair/${encodeURIComponent(normalizePairCode(code))}`
  )
  return response.data
}

export const confirmPair = async (code: string, name: string): Promise<PairConfirmResponse> => {
  const response = await chatApiClient.post<PairConfirmResponse>('/api/machines/pair/confirm', {
    code: normalizePairCode(code),
    name,
  })
  return response.data
}

// Where this deployment's users download the client (a release folder with
// the binaries, SHA256SUMS and install scripts).
export const fetchDownloadURL = async (): Promise<string> => {
  const response = await chatApiClient.get<{ download_url: string }>('/api/machines/install')
  return response.data?.download_url ?? ''
}

// The token comes from the link mochy opened (?pair=); it names the
// same pending pairing as the code, without anything to type.
export const fetchPairPreviewByToken = async (token: string): Promise<PairPreview> => {
  const response = await chatApiClient.get<PairPreview>('/api/machines/pair', {
    params: { token },
  })
  return response.data
}

export const confirmPairByToken = async (
  token: string,
  name: string
): Promise<PairConfirmResponse> => {
  const response = await chatApiClient.post<PairConfirmResponse>('/api/machines/pair/confirm', {
    token,
    name,
  })
  return response.data
}

// "" means no machine is mounted to this conversation.
export const fetchSessionMachine = async (threadId: string): Promise<string> => {
  const response = await chatApiClient.get<BranchEnvironmentResponse>(
    `/api/branches/${encodeURIComponent(threadId)}/environment`
  )
  return response.data?.mounts?.[0]?.machine_id ?? ''
}

// Mounts (machineId) or unmounts ("") right away, even during a running reply.
// Native endpoints return 204 No Content; returns the applied machine id.
export const putSessionMachine = async (threadId: string, machineId: string): Promise<string> =>
  requestWithPolicy(
    async (signal) => {
      const encodedId = encodeURIComponent(threadId)
      const trimmed = machineId.trim()
      if (trimmed !== '') {
        await chatApiClient.post(
          `/api/branches/${encodedId}/environment/mounts`,
          { machine_id: trimmed },
          { signal }
        )
        return trimmed
      }
      await chatApiClient.delete(`/api/branches/${encodedId}/environment/mounts`, { signal })
      return ''
    },
    // Not idempotent across a concurrent change from another tab; never retry.
    { retryCount: 0, timeoutMs: 10000 }
  )

// The owner's default machine, what a new conversation mounts, and this
// server's own host, which fetchMachines leaves out; "" is none. sandbox
// says a sandbox runs, the only place to work without a machine.
export const fetchDefaultMachine = async (): Promise<{
  machineId: string
  hostId: string
  sandbox: boolean
}> => {
  const response = await chatApiClient.get<DefaultMachineResponse>('/api/environment/default')
  return {
    machineId: response.data?.machine_id ?? '',
    hostId: response.data?.host_id ?? '',
    sandbox: !!response.data?.sandbox,
  }
}

// Sets the owner's default machine ("" = none) immediately.
// Native PUT returns 204 No Content; return the trimmed machine id.
export const putDefaultMachine = async (machineId: string): Promise<string> =>
  requestWithPolicy(
    async (signal) => {
      const trimmed = machineId.trim()
      await chatApiClient.put('/api/environment/default', { machine_id: trimmed }, { signal })
      return trimmed
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
