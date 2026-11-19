<template>
  <div class="flex h-screen w-full items-center justify-center text-ink relative z-[1] bg-muted/20">
    <div class="rounded-xl border border-edge bg-background/70 px-8 py-10 text-center shadow-1">
      <p class="text-sm text-ink-2">404</p>
      <h1 class="mt-2 text-2xl font-semibold">页面不存在</h1>
      <p class="mt-2 text-sm text-ink-2">请检查地址，或返回首页继续使用。</p>
      <router-link
        to="/"
        class="mt-6 inline-flex items-center rounded-md bg-primary px-4 py-2 text-sm text-primary-foreground hover:bg-primary/90"
      >
        返回首页
      </router-link>
    </div>
  </div>
</template>
