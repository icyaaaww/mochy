<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import logoMochy from '@/assets/logo_mochy.svg?raw'
import { useAuth } from '@/features/auth'
import { isApiClientError } from '@/shared/api/errors'
import { AlertCircle, Eye, EyeOff, Loader2 } from '@/shared/icons'
import { consumeSpaLoginReturn } from '@/shared/lib/loginReturn'
import BrandMark, { type BrandArt } from '@/shared/ui/BrandMark.vue'

const route = useRoute()
const router = useRouter()
const { loginWithPassword } = useAuth()

const siteMark: BrandArt = {
  svg: logoMochy,
  ground: 'var(--brand-mochy-ground)',
  ink: 'var(--brand-mochy-fg)',
}

const password = ref('')
const showPassword = ref(false)
const submitting = ref(false)
const errorMessage = ref('')
const passwordInputRef = ref<HTMLInputElement | null>(null)

onMounted(() => {
  passwordInputRef.value?.focus()
})

const clearInlineError = () => {
  if (errorMessage.value) errorMessage.value = ''
}

const resolveErrorMessage = (err: unknown): string => {
  if (isApiClientError(err)) {
    if (err.status === 401 || err.kind === 'unauthorized') {
      return '密码不正确，请重试'
    }
    if (err.status === 429) {
      return '尝试过于频繁，请稍后再试'
    }
    if (err.status === 503) {
      return '认证服务暂不可用，请稍后再试'
    }
    if (err.kind === 'network' || err.kind === 'timeout') {
      return '网络连接异常，请检查后重试'
    }
  }
  return '登录失败，请稍后重试'
}

const handleSubmit = async () => {
  if (submitting.value || !password.value.trim()) return
  submitting.value = true
  errorMessage.value = ''
  try {
    await loginWithPassword(password.value)
    const dest = consumeSpaLoginReturn(
      typeof route.query.return_to === 'string' ? route.query.return_to : undefined
    )
    await router.replace(dest)
  } catch (err) {
    errorMessage.value = resolveErrorMessage(err)
    await nextTick()
    passwordInputRef.value?.focus()
    passwordInputRef.value?.select()
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="relative z-[1] flex min-h-dvh w-full items-center justify-center px-4 py-8 text-ink">
    <section
      class="workspace-material relative w-full max-w-[360px] rounded-2xl p-6 sm:p-8"
      aria-labelledby="mochy-login-title"
    >
      <div class="flex flex-col items-start">
        <div class="h-12 w-12 overflow-hidden rounded-xl shadow-0">
          <BrandMark :art="siteMark" context="tile" />
        </div>
        <h1 id="mochy-login-title" class="mt-4 text-base font-medium text-ink">登录 Mochy</h1>
        <p class="mt-1 text-sm text-ink-2">输入访问密码以继续</p>
      </div>

      <form class="mt-6 flex flex-col gap-4" @submit.prevent="handleSubmit">
        <div class="flex flex-col gap-2">
          <label for="mochy-login-password" class="sr-only">访问密码</label>
          <div class="relative flex items-center">
            <input
              id="mochy-login-password"
              ref="passwordInputRef"
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              name="password"
              autocomplete="current-password"
              :disabled="submitting"
              :aria-invalid="errorMessage ? 'true' : undefined"
              :aria-describedby="errorMessage ? 'mochy-login-error' : undefined"
              placeholder="访问密码"
              class="login-input surface-input h-10 w-full rounded-md pl-3 pr-11 text-sm text-ink placeholder:text-ink-3"
              @input="clearInlineError"
            />
            <button
              type="button"
              class="login-reveal-btn absolute right-0 inline-flex h-10 w-10 items-center justify-center rounded-md text-ink-3 transition-colors hover:text-ink-2"
              :disabled="submitting"
              :aria-label="showPassword ? '隐藏密码' : '显示密码'"
              :aria-pressed="showPassword"
              @click="showPassword = !showPassword"
            >
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </div>

          <p
            v-if="errorMessage"
            id="mochy-login-error"
            role="alert"
            class="flex items-center gap-2 text-xs text-danger-ink"
          >
            <AlertCircle :size="14" class="shrink-0" />
            <span>{{ errorMessage }}</span>
          </p>
        </div>

        <button
          type="submit"
          class="ms-btn ms-btn-primary ms-btn-lg w-full"
          :disabled="submitting || !password.trim()"
        >
          <Loader2 v-if="submitting" :size="16" class="animate-spin" />
          <span>{{ submitting ? '正在登录…' : '登录' }}</span>
        </button>
      </form>
    </section>
  </main>
</template>

<style scoped>
.login-input[aria-invalid='true'] {
  box-shadow: inset 0 0 0 1px var(--danger);
}

.login-input[aria-invalid='true']:focus-visible {
  background-color: var(--field);
  box-shadow:
    inset 0 0 0 1px var(--danger),
    0 0 0 3px var(--danger-soft);
}

.login-input:disabled,
.login-reveal-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.login-reveal-btn:focus-visible {
  outline: 2px solid var(--mark);
  outline-offset: -2px;
}
</style>
