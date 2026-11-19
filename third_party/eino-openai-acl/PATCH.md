# Eino Chat Completions 用量修正

来源是 `github.com/cloudwego/eino-ext/libs/acl/openai` v0.1.17。保留上游源码、测试、模块元数据和 Apache 2.0 许可证。

`Client.Stream` 缓存没有正文的用量帧。上游在这帧之后发生读取错误时，先发出已收到的用量，再传递原错误。正常结束沿用上游逻辑。端到端回归用例是 `TestAggregatePublicBillMatchesSourceAudit`。上游发布包含等效修复的版本后可删除本地替换。
