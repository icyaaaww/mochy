# eino 与 eino-ext

eino 框架（`github.com/cloudwego/eino`，主要用 adk）和模型适配库 eino-ext 的行为事实。路径相对仓库根目录。当前版本见 `go.mod`：eino v0.9.22，eino-ext openai v0.1.13、claude v0.1.26（本地补丁）、gemini v0.1.37、openrouter v0.1.10。

## adk

### 工具通过每次调用的 option 传给模型

- 事实：adk 的 ChatModelAgent 每次调模型时，用 `model.WithTools(toolInfos)` 这个 call option 把工具传进 Generate/Stream（adk `chatmodel.go`），不是事先调模型的 `WithTools` 方法绑好。adk 的注释也不建议在 WrapModel 里改工具。
- 后果：自己包一层模型时，如果只在 `WithTools` 方法里记工具，可能拿不到 adk 实际传的工具；要看工具得读 call option（`model.GetCommonOptions(...).Tools`）。
- 我们的处理：模型包装层两条路都接：`model/app/attempt.go` 的 `candidateModel` 实现了 `WithTools`，Generate/Stream 把 adk 传来的 opts 原样转给真正的客户端。
- 适用：eino v0.9.22。

### 包装层的顺序：failover → retry → 用户 handler → 模型

- 事实：adk 给模型套包装的顺序是 failover 在最外，然后 retry，然后用户注册的 handler，最里面是模型。`BeforeModelRewriteState` 在 retry 之外执行，重试时不会再执行一遍。
- 后果：在 `BeforeModelRewriteState` 里做的事（比如从收件箱取新消息）每次模型调用只做一次，重试复用同一份状态；在 handler 里做的事则每次重试都会重做。
- 我们的处理：当前代码不用 adk 的 retry，只用 failover：`model/app/router.go` 的 `Bind` 返回 `ModelFailoverConfig`，要不要换候选由 `model/app/call.go` 的 `shouldFailover` 判断。停靠、让出、领取新输入这类每次模型调用前只做一次的边界动作，放在 `run/app/loop/loop.go` 的 `BeforeModelRewriteState`。
- 适用：eino v0.9.21 读源码，v0.9.22 结构相同。

### retry 的 ShouldRetry 会读完整条流再判断

- 事实：adk 的 `ModelRetryConfig.ShouldRetry` 要先把整条流读完，拿到完整输出才判断要不要重试；旧的 `IsRetryAble` 只看错误。
- 后果：如果下游有“等流结束才放行”的环节（比如一边把流转发给客户端、一边等消费者确认），就会三方互相等待：ShouldRetry 等流读完，转发方等重试判决，消费者等转发。整条链死锁。
- 我们的处理：当前代码不用 adk 的 retry。旧系统做法：只用 `IsRetryAble`，不用 `ShouldRetry`。
- 适用：eino v0.9.21–v0.9.22。

### 自注册的 EventSender 拿不到 failover 配置，流中途失败会留下已发的块

- 事实：自己注册 EventSender 包装时，handler 拿到的 ModelContext 只带 retry 配置，不带 failover 配置。所以 failover 换模型时那次失败的流，不会被标成“将要重试”。另外，流中途失败时，已经发出去的块会留在事件流里，后面再补一个“将重试”错误。
- 后果：消费方会把失败那次的半截输出当成正式内容，和重试后的输出拼在一起。
- 我们的处理：当前代码规定已经输出过内容就不切换（`model/domain/failure.go` 的 `Switchable`）；兼容层流里有 `round_discard` 事件，告诉客户端撤回这一轮（`host/compat/stream/custom.go`）。旧系统做法：自己给换渠道的错误打标记（`channelSwitchError`），流中途失败时让消费方撤回这一轮，而不是确认它。
- 适用：eino v0.9.21 读源码。

### RetryExhaustedError 的 Unwrap 拿不到真实错误

- 事实：`adk.RetryExhaustedError.Unwrap()` 返回的是哨兵 `ErrExceedMaxRetries`，不是最后一次的真实错误（adk `retry_chatmodel.go`）。
- 后果：用 `errors.Is`/`Unwrap` 链找上游错误，只能找到“超过最大重试次数”，用户看不到真实的上游报错。
- 我们的处理：当前代码不用 adk 的 retry。旧系统做法：`errors.As` 取出 `RetryExhaustedError`，读它的 `LastErr`。
- 适用：eino v0.9.22。

### TurnLoop 只在轮次边界抢占

- 事实：`adk.TurnLoop` 的抢占只发生在轮次边界。
- 后果：用它做“用户插话立刻进入当前轮”做不到，插话要等这一轮跑完。
- 我们的处理：不用 TurnLoop，在每次模型调用前的边界上处理新输入（`run/app/loop/loop.go` 的 `BeforeModelRewriteState`）。
- 适用：eino v0.9.21 实测。

### 取消与检查点

- 事实：eino v0.9.21 的 `CancelAfterChatModel` 和 `CancelAfterToolCalls` 都会写检查点，恢复时不重新生成、不重放；取消会吸收委派中的中断。
- 后果：靠这套机制做“优雅停机后恢复”时，恢复点之前的模型输出和工具调用不会再跑一遍。
- 我们的处理：当前代码不用 eino 的检查点做恢复，历史本身就是检查点。待核实：这条是 v0.9.21 时的实测，v0.9.22 未复测。
- 适用：eino v0.9.21。

## eino-ext

### claude v0.1.26：Stream 里有数据竞争

- 事实：eino-ext claude v0.1.26 的 Stream 里，worker goroutine 写了外层的具名返回值 `err`，和 Stream 返回时并发写同一个变量，`-race` 下报 DATA RACE。上游 issue #1004；修法相同的 PR #1018、#1029 到 2026-11-01 仍未合并。
- 后果：不打补丁时，`-race` 测试必挂。
- 我们的处理：`go.mod` 的 replace 指向 `./third_party/eino-claude`，补丁说明在 `third_party/eino-claude/PATCH.md`。升级 claude 适配器时不能只改版本号：先确认上游已合并并发版，再删掉 replace 和 third_party，用 `-race` 跑 Claude 适配器的测试验证。不要重复提 PR。
- 适用：eino-ext claude v0.1.26。

### gemini v0.1.25：同名工具并行调用会合成一个

- 事实：eino-ext gemini v0.1.25 把工具名当作调用 ID。同一轮里并行调用两次同名工具时，流式合并把它们合成一个调用，arguments 是两段 JSON 首尾相接。v0.1.33 改成 UUID 后修复。
- 后果：这条坏掉的调用存进历史后，这个会话之后每一轮都 unmarshal 失败（毒丸）。升级依赖也救不回已经坏掉的历史。
- 我们的处理：依赖不得回退到 v0.1.33 之前，当前是 v0.1.37。
- 适用：eino-ext gemini < v0.1.33。

### gemini：带图回复的文字写两份，草稿图不过滤

- 见 [model-protocols.md](model-protocols.md) 的“出图模型的几个坑”。

### deepseek 客户端拒绝非文本输入

- 见 [model-protocols.md](model-protocols.md) 的“用 OpenAI 客户端，不用 eino-ext deepseek 客户端”。

### 流式用量已返回，下一帧读取失败

Chat Completions 的最后一个用量帧可以只有 token 数。若下一帧损坏，SDK 必须先交付已收到的用量再返回读错误，否则失败尝试会漏扣余额。修正在 `third_party/eino-openai-acl`，来源和移除条件见其 `PATCH.md`。
