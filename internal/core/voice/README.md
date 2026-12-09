# Teams 语音转写

`voice.New` 将 ASR 识别器适配为引擎的 `Transcriber` 接口。`Transcribe`
接收已下载的本地文件路径，返回去掉首尾空白的转写文本。空语言表示自动检测。
识别器仍在准备时，错误携带 `engine.ErrTranscribeLater`，附件保持待处理。
首次下载时，`TranscribeWithNotice` 把 ASR 准备说明交给引擎。
引擎立即写入 outbox。每条入站消息最多发一次，资产就绪后再发语音不提示。
其他失败的用户文案省略本地诊断行。`Close` 释放识别器资源。

## 附件分类

pih 与 cxp 基准 `origin/main`（`91d1f011`）使用相同的分类规则。
Teams 适配器从以下两种卡片的 `media[].url` 提取 hosted content ID，
将媒体归为 `FileVoice`。下载时使用当前聊天和消息的 ID 构造 Graph 路径。
[分类实现](../../channel/teams/receive.go)

- `application/vnd.microsoft.card.audio`
- `application/vnd.microsoft.card.video`

来自允许的 OneDrive 或 SharePoint HTTPS 主机的 `reference` 附件属于
`FileDoc`。文件名后缀和下载响应的 MIME 类型都不改变此分类。仅出现在
HTML 正文中的 hosted content URL 按图片处理。`audio/mp4` 等直接用作
附件 `contentType` 的 MIME 类型归为不支持。引擎只对 `FileVoice` 调用 ASR，
并将成功的转写追加到原语音消息和发给 Pi 的输入。

## 复测

使用 Teams 聊天中的语音录制功能，在专用 work chat 发一段语音。
用 Graph `GET /chats/{chat-id}/messages/{message-id}` 查看消息。
cxp 的 VOICE 场景使用以下读取结构。离线测试可调用 fake Graph 的
`PostVoiceAsUser` 生成等价消息。[离线夹具](../../../e2e/fakegraph/content.go)

```json
{
  "id": "<message-id>",
  "messageType": "message",
  "body": {"contentType": "html", "content": "<attachment id=\"<card-id>\"></attachment>"},
  "attachments": [{
    "id": "<card-id>",
    "contentType": "application/vnd.microsoft.card.audio",
    "contentUrl": null,
    "name": "voice.ogg",
    "content": "{\"media\":[{\"url\":\"https://graph.microsoft.com/v1.0/chats/<chat-id>/messages/<message-id>/hostedContents/<hosted-id>/$value\"}]}"
  }]
}
```

`content` 是 JSON 字符串。卡片 ID 与 HTML 占位符一致。媒体字节由
`GET /chats/{chat-id}/messages/{message-id}/hostedContents/{hosted-id}/$value`
返回。示例为 Graph 读取结果。真实 Graph 的 POST 能否构造这类录音卡片
尚未验证。成功时，原语音消息追加转写，Pi 收到转写文本。

容器测试使用 `voice_e2e_scratch` 指定的专用可写目录。

```sh
go test -race -count=1 ./internal/core/voice/...
go test -race -count=1 ./internal/asr -run '^TestTeamsFirstVoicePreparationNotice$'
go test -race -count=1 ./internal/channel/teams -run '^TestInboundAttachmentsClassified$'
./scripts/e2e-container.sh "$voice_e2e_scratch" -run '^TestVoiceExternalCommand$' -v
```
