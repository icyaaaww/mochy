import { ref } from 'vue'

export interface ConfirmRequest {
  title: string
  body?: string
  confirm: string
  danger?: boolean
}

export const request = ref<ConfirmRequest | null>(null)
let resolve: ((ok: boolean) => void) | null = null

/** Asks in the app's own dialog; resolves true when confirmed. */
export const confirmAction = (req: ConfirmRequest) =>
  new Promise<boolean>((done) => {
    resolve?.(false)
    request.value = req
    resolve = done
  })

export const answer = (ok: boolean) => {
  resolve?.(ok)
  resolve = null
  request.value = null
}
