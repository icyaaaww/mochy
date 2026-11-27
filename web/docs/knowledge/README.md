# 浏览器与平台知识

Mochy 前端（Vue 3 + Vite + Tailwind v4，PWA，含 iOS 主屏 standalone）在浏览器、平台和第三方库上踩过并核实过的事实。这些内容不是代码规范，但不知道它们会出 bug，或者把排查带偏。

- [ios.md](ios.md)：iOS 的键盘、输入法、惯性滚动、点击丢失，以及主屏 web app 的视口、地址栏、侧滑返回和后台回收。
- [webkit.md](webkit.md)：WebKit 的侧滑返回快照、`linear()` 缓动不走合成器、跨线程动画、截图导出，以及 Playwright WebKit 和真实 Safari 的差异。
- [chrome.md](chrome.md)：Chrome 的指针捕获顺序、Backdrop Root 与毛玻璃合成、`zoom` 几何读数、截图导出和文件读取。
- [web-platform.md](web-platform.md)：两个引擎都成立、但容易忘的 CSS / SVG / JS 规则。
- [testing-tools.md](testing-tools.md)：jsdom、vitest、Playwright、iOS 模拟器 / XCUITest 和探针的怪癖，以及对应的绕法。
- [libraries.md](libraries.md)：TanStack Virtual、md-editor-v3、DOMPurify、markdown-it、Vue 3、Tailwind v4、modern-screenshot、Hugeicons 里文档看不出来的行为。

## 每条的格式

- 事实：一句话，带上版本、属性名、触发条件。
- 后果：不知道它会出什么问题。
- 我们的处理：代码怎么应对，给出仓库相对路径和符号名。代码里已经没有的写"曾经的做法"。
- 复现与验证：有的话写上。
- 观察：观察时间和版本。浏览器行为会变，升级后要复核。

标了"待核实"的内容，是没能独立复现或找到出处的部分。用它下结论之前先验证。

## 维护

- 只收对其他开发者也成立的事实。只属于某台机器或某个服务器的坑不收。
- 新增一条之前先搜一下，同一个事实只写在一处，其他地方用链接引用。
- 改动"我们的处理"里提到的代码时，同步更新对应条目，或者把它改成"曾经的做法"。
