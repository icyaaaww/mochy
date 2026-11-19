# 组件与模块约定（Component Conventions）

这份文档想解决一件很具体的事：当我们要写一个新功能，或者要改一个旧页面时，代码应该放在哪里、可以依赖什么、不应该直接碰什么。规则不追求“很学术”，只追求大家写起来不纠结、后面的人接手也不痛苦。

## 1. 目录边界（放哪儿）

### `src/shared/*`

`shared` 放“通用能力”，它的目标是：不管是 Chat、Auth，还是别的功能，都能拿来复用。

- 允许：工具函数、通用 composable、通用类型、通用 store（比如主题、全局 API 配置）。
- 不允许：直接 import `features/*` 里的业务逻辑（shared 不依赖 features）。

常见子目录：

- `src/shared/composables/*`：通用的 Vue composable，比如事件监听、媒体查询、导航跳转封装。
- `src/shared/lib/*`：更底层的实现，比如 storage、request 之类的。
- `src/shared/api/*`：通用 API 客户端或通用 API 方法（不要写页面级逻辑）。
- `src/shared/stores/*`：全局 store（偏好、配置等）。

### `src/features/<feature>/*`

`features` 放“某个业务功能”的代码。比如 `auth`、`chat`。

- 允许：依赖 `shared` 的东西。
- 尽量不要：跨 feature 互相 import（真的需要就把公共部分提到 shared）。

常见子目录：

- `api/`：这个 feature 自己的接口封装（通常会复用 shared/api 的基础设施）。
- `composables/`：这个 feature 的组合逻辑（业务状态编排、调用 store/api 等）。
- `stores/`：这个 feature 的 Pinia store。
- `types/`：这个 feature 的类型定义。

### `src/components/*` 和 `src/layout/*`

- `components`：偏“可视化的组件”，通常接收 props / emit 事件，尽量不在里面放太多业务状态。
- `layout`：页面级布局组件，负责摆放侧边栏、内容区、路由出口之类的结构。

## 2. 依赖方向（谁可以依赖谁）

用一句话记：业务往下依赖，通用不往上依赖。

- `layout` / `components` 可以依赖 `features` 和 `shared`。
- `features` 可以依赖 `shared`。
- `shared` 不能依赖 `features`。

这样做的好处是：shared 才能真的“共享”，不会被某个业务绑死。

## 3. 浏览器 API 访问约定（不要到处直接用 window / document）

为了让代码更好测、更好迁移，也避免监听器忘记清理，我们把一些“容易散落”的浏览器 API 访问集中封装。

### 3.1 事件监听：用 `useEventListener`

如果你需要 `addEventListener/removeEventListener`，优先用：

- `src/shared/composables/useEventListener.ts`

原因很简单：

- 它会跟着组件生命周期自动解绑，减少泄漏风险。
- target 是 ref 时，也能在 ref 变化时重新绑定。
- 写法上也能避免在 setup 顶层直接引用 `document`（SSR 或测试环境更安全）。

### 3.2 媒体查询：用 `useMediaQuery`

如果你需要 `window.matchMedia`，优先用：

- `src/shared/composables/useMediaQuery.ts`

原因：

- 自动监听 `change`，并在组件卸载时清理监听。
- 你拿到的是一个 `Ref<boolean>`，在模板和 watch 里都很好用。

### 3.3 页面跳转：用 `useNavigation`

如果你需要 `window.location.href` / `window.location.replace`，优先用：

- `src/shared/composables/useNavigation.ts`

原因：

- 默认实现还是走浏览器真实跳转，但测试时可以替换成假的 service，避免单测里真的跳页面。
- 业务代码只关心“跳到哪里”，不需要关心“怎么跳”。

## 4. 本地持久化约定（不要直接写 localStorage）

如果要存“用户选择/配置”，不要在业务代码里直接 `localStorage.getItem/setItem`，统一走：

- `src/shared/lib/storage/appStorage.ts`

原因：

- key 统一管理，避免各种 magic string 到处飞。
- 支持版本化和旧 key 迁移（LEGACY_KEY_MAP）。
- 对 `localStorage` 不可用（隐私模式/权限限制/SSR）时更安全，不会把整个 app 启动搞崩。

## 5. 组件写法的小约定（尽量统一）

这些不是硬性规则，但建议保持一致：

- 组件的输入输出尽量靠 `props` 和 `emit`，不要用全局变量偷偷通信。
- 和 UI 有关的状态（比如“下拉菜单是否打开”）放在组件里；跨组件共享的状态（比如“当前用户”、“API baseUrl”）放 store。
- 业务复杂的逻辑，先抽到 `features/<feature>/composables/*`，组件里尽量只做“调用”和“渲染”。

## 6. 快速自检清单（写完前看一眼）

- 我是不是在业务代码里直接用了 `localStorage`？如果是，能不能改成 `appStorage`？
- 我是不是手写了 `addEventListener`，但没有在卸载时移除？如果是，能不能改成 `useEventListener`？
- 我是不是在多个地方拼了同一个 storage key / URL？如果是，能不能集中到 shared？
- 我是不是让 `shared` 依赖了 `features`？如果是，要不要把依赖反过来，或者把公共部分上移？

