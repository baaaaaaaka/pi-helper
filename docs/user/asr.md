# Teams 语音转写

在工作聊天发送语音或带音轨的视频片段，pih 在主机上运行自动语音识别（ASR），把文字交给 Pi 作为任务输入。在单人工作聊天，可在原消息中看到转写和回执。转写容易误认文件名、路径和命令，关键内容可补发文字。

## 首次转写

默认后端在首次需要时获取经校验的 llama-server、FFmpeg 和模型文件。主机需要访问资产来源，缓存应可写且允许执行，预留约 2 GB。准备期间可能收到 `Voice transcription pending:`，原语音在准备完成后继续处理。

如果识别失败，回复会显示原因。比如空录音可能看到：

```text
Voice transcription failed: no speech was recognised in the recording. Next: resend the recording closer to the microphone, or type the message.
```

失败的语音请求不会启动 Pi 任务。按提示处理后重发录音，或改用文字。使用外部转写程序时，可以在启动前台桥接时设置 `PIH_TEAMS_ASR_COMMAND`，值为转写程序的绝对路径。pih 默认将媒体路径作为参数传给程序，并读取标准输出中的文字。
