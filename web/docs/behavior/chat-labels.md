# 对话里的时间与 AI 名称

时间标签说明内容发生的时间；AI 名称说明谁开始了一段发言，两者独立判断。桌面、单机和云端采用同一规则。

## 时间

新的独立内容单元出现时，首条内容、跨自然日、距上一段最后实质内容严格超过五分钟，任一满足就显示居中时间。按用户时区显示，当天只写时刻，非当天带日期，跨年带年份。

正文、思考增量、新图片、新工具卡和独立通知延续内容时间。转圈、心跳、工具参数、详情日志、已有工具卡的完成状态不延续。持续输出八分钟后立即出现下一气泡，只算短间隔。

时间随新内容出现，不因空等满五分钟插入。占位没有内容时间。已经出现的分隔不会被前一个气泡的迟到更新抹掉。同一个气泡暂停后续写保持完整，不拆 Markdown，后续新气泡也不补标已经过去的停顿。

## 署名

首次 AI 内容、用户发言之后、Agent 或模型身份变化、主 AI 本次执行结束后重新启动，显示名称。同一执行中的正文、思考和工具卡共用署名；时间分隔、跨日、渠道切换、内部重试、网络重连和执行接管本身不触发署名。

模型身份按所选模型识别，渠道上游别名不构成新身份。流式和历史消息的气泡头像、模型署名和 Agent 副标题都按所选模型查目录，查不到时沿用消息里的上游 ID。被替代输出单独折叠，其署名不能替后面的当前回复署名。

运行中插入的系统通知保留署名连续性；唤醒已结束主 AI 的通知开启新的发言。长等待后先出现通知，时间放在通知前；随后立即出现的 AI 回复不重复时间。

## 展示与数据

先确定时间、身份与重新发言边界，再在边界内合并工具卡。思考结束后隔了超过五分钟或跨日才出现首张工具卡时，思考与工具保留独立行；后续正文到达也保留这条分隔。分支、压缩和被替代输出仍保留原有边界。分享片段首条内容提供时间锚点，首次 AI 内容提供署名。

内容首末时间由服务端记录，流式、历史与重放共用；传输时间和客户端接收时间不作为新记录的内容时间。时间随现有消息和事件保存，不增加逐 token 数据库写入，不增加请求往返。旧记录缺少内容时间时沿用原有创建时间。

- 代码：`features/chat/utils/conversationLabels.ts`、`conversationDisplayMessages.ts`、`contentTiming.ts`；`components/chat/ChatCard.vue`；后端 `run/app/loop/content_timing.go`、`msg/wire/timing.go`。
- 测试：`conversationLabels.test.ts`、`chatLabels.integration.test.ts`、`MessageBubble.sender.test.ts`、`e2e/live/chat-smoke.live.ts`；后端 `TestContentTimingSurvivesRecovery`、`TestContentTimeSurvivesStreamEncoding`、`TestDeliveredNoticeKeepsTimingAndContinuity`。
