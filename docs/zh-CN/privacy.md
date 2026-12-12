# 隐私与数据流

[English](../en/privacy.md) | 简体中文

## 主机上的数据

Cove 把设置和工作区信息保存在配置目录的 `preferences.json`，把对话保存在 `threads/`。默认目录为 macOS 的 `~/Library/Application Support/cove`、Linux 的 `${XDG_CONFIG_HOME:-$HOME/.config}/cove` 和 Windows 的 `%AppData%\cove`。对话可能包含提示词、回复和工具输出。附件和生成的图片可能在本机留存副本。Cove 根据主机上的 Git 仓库和工作树生成 Diff。

## 数据发往哪里

- **Agent CLI。** Cove 将提示词和选中的附件交给本机 Agent CLI。CLI 及其模型服务商决定传给模型哪些信息，也可能另存会话；其中可能包含 Agent 收集的仓库上下文和工具输出。
- **移动端同步。** 配对手机通过局域网或 Tailscale 连接 Cove 主机，可读取工作区信息、对话、工具输出、审批请求和请求查看的 Diff。手机端用 iOS 钥匙串或 Android Keystore 加密保护配对凭据；主机在 `remote-devices.json` 中保存配对记录，只保存访问令牌的哈希。手机会向主机发送客户端标识，供主机在重新配对时替换旧授权。断开连接后，手机仍会保留这个标识。iOS 在仅限本机的独立钥匙串条目中保存供应商标识或随机 UUID。Android 沿用已有的 UUID，新安装时优先使用 Android ID 生成的 Cove 专用 SHA-256 摘要，原始 Android ID 仅留在手机上。
- **通知和第三方服务。** 如果主机配置了 APNs 且手机注册了推送令牌，Apple 会收到令牌及通知内容，可能包括审批命令、仓库与分支名、会话摘要或活动状态。Git 推送和 PR 走所配置的远端与 `gh`。更新检查会访问 GitHub 等发布来源，CLI 更新走该 CLI 的分发渠道。

## 管理和分享

在 Cove 中删除会话可移除它在 Cove 里的对话记录。Agent CLI 的历史和 Git 工作树另行管理。可在手机应用的主机设置里撤销已配对设备，也可按 [Tailscale 指南](tailscale-setup.md#6-可选加固访问权限)在主机端撤销，使设备的配对凭据失效。关闭桌面端移动同步会停止接受新连接。要断开仍在运行的连接，请在主机上退出 Cove 或停止 `cove serve`。

公开提交日志或截图前，请移除令牌、配对链接、私有路径和仓库内容。隐私相关问题可以发邮件到 [hi@mrong.me](mailto:hi@mrong.me?subject=Cove%20privacy%20question)。
