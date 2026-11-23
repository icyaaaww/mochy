# Eino Chat Completions 用量修正

来源是 `github.com/cloudwego/eino-ext/libs/acl/openai` v0.1.17。保留上游源码、测试、模块元数据和 Apache 2.0 许可证。

`Client.Stream` 缓存没有正文的用量帧。上游在这帧之后发生读取错误时，先发出已收到的用量，再传递原错误。正常结束沿用上游逻辑。端到端回归用例是 `TestAggregatePublicBillMatchesSourceAudit`。上游发布包含等效修复的版本后可删除本地替换。

## 回复注解

Chat Completions 的一些方言（OpenRouter 的 web 插件等）在回复消息里带 `annotations`，其中 `url_citation` 给出引用网页的 URL、标题，有时还有摘录。go-openai 分支不认识这个字段，只把它留在消息的 `ExtraFields` 里，上游随即丢掉。Mochy 的模型搜索经非流式 `Generate` 发出并从这些结构化注解里取命中，所以 `Generate` 把它解码后放在消息 Extra 的 `openai-annotations` 下（`GetAnnotations`）。所有非流式 Chat Completions 回复都经过这里，而只有搜索读注解，所以注解解不开时记一条警告日志并略过，不让回复失败。回归用例在 `annotations_test.go`。上游能保留注解后可删除这部分修改。
