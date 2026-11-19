export interface NavigationService {
  getOrigin: () => string
  assign: (url: string) => void
  replace: (url: string) => void
}

const createWindowNavigationService = (): NavigationService => {
  return {
    getOrigin: () => {
      if (typeof window === 'undefined') {
        return ''
      }
      return window.location.origin
    },
    assign: (url: string) => {
      if (typeof window === 'undefined') {
        return
      }
      window.location.href = url
    },
    replace: (url: string) => {
      if (typeof window === 'undefined') {
        return
      }
      window.location.replace(url)
    },
  }
}

let navigationService: NavigationService = createWindowNavigationService()

/**
 * 给测试用：允许替换掉默认的 window 实现，避免单测里真的跳转页面。
 */
export const setNavigationService = (service: NavigationService): void => {
  navigationService = service
}

export const getNavigation = (): NavigationService => {
  return navigationService
}
