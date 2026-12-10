# Privacy and data flow

[简体中文](#简体中文)

## On your Cove host

Cove keeps settings and workspace metadata in `preferences.json` and conversation history in `threads/` in the Cove configuration directory. By default that directory is `~/Library/Application Support/cove` on macOS, `${XDG_CONFIG_HOME:-$HOME/.config}/cove` on Linux, and `%AppData%\cove` on Windows. Chat history can include prompts, replies, and tool output. Cove can save copies of attachments and generated images locally. Cove computes diffs from the Git repositories and worktrees on the host.

## When data leaves the host

- **Agent CLI.** Cove passes prompts and selected attachments to the installed CLI. The CLI and its configured provider determine what is sent to the model, including any repository context or tool output the agent collects. The CLI may also keep its own session history.
- **Mobile sync.** A paired phone connects to your Cove host over LAN or Tailscale. It can receive workspace metadata, chats, tool output, approval requests, and requested diffs. Mobile credentials are stored in the iOS Keychain or encrypted using the Android Keystore. The host keeps pairing records in `remote-devices.json` and stores the bearer token as a hash.
- **iOS push and Live Activities.** If you configure APNs on the host and the phone registers a push token, Apple receives the token and notification payload. Depending on the event, the payload can contain command text, repository and branch names, session snippets, or activity status.
- **Git and updates.** Pushes and pull requests use your configured Git remote and `gh`. Update checks contact release sources such as GitHub. CLI updates use the CLI's configured distribution channel.

## Manage and share data

Delete a session in Cove to remove its local conversation history. Agent CLI histories and Git worktrees have separate controls. To invalidate a phone's pairing credentials, revoke it from the paired-device list in the mobile app's host settings or follow the [host-side removal steps](tailscale-setup.md#6-可选加固访问权限). Turning off mobile sync stops new connections. To close any active connections, quit Cove or stop `cove serve` on the host.

Public issue reports can be read by anyone. Share only the relevant parts of logs or screenshots after removing tokens, pairing URLs, private paths, and repository contents. For private questions about this policy, email [hi@mrong.me](mailto:hi@mrong.me?subject=Cove%20privacy%20question).

## 简体中文

**主机上的数据。** Cove 把设置和工作区信息保存在配置目录的 `preferences.json`，把对话保存在 `threads/`。默认目录为 macOS 的 `~/Library/Application Support/cove`、Linux 的 `${XDG_CONFIG_HOME:-$HOME/.config}/cove` 和 Windows 的 `%AppData%\cove`。对话可能包含提示词、回复和工具输出。附件和生成的图片可能在本机留存副本。Cove 根据主机上的 Git 仓库和工作树生成 Diff。

**数据发往哪里。** Cove 将提示词和选中的附件交给本机 Agent CLI。CLI 及其模型服务商决定传给模型哪些信息，也可能另存会话；其中可能包含 Agent 收集的仓库上下文和工具输出。配对手机通过局域网或 Tailscale 连接 Cove 主机，可读取工作区信息、对话、工具输出、审批请求和请求查看的 Diff。手机端用 iOS 钥匙串或 Android Keystore 加密保护配对凭据；主机在 `remote-devices.json` 中保存配对记录，只保存访问令牌的哈希。

**通知和第三方服务。** 如果主机配置了 APNs 且手机注册了推送令牌，Apple 会收到令牌及通知内容，可能包括审批命令、仓库与分支名、会话摘要或活动状态。Git 推送和 PR 走所配置的远端与 `gh`。更新检查会访问 GitHub 等发布来源，CLI 更新走该 CLI 的分发渠道。

**管理和分享。** 在 Cove 中删除会话可移除它在 Cove 里的对话记录。Agent CLI 的历史和 Git 工作树另行管理。可在手机应用的主机设置里撤销已配对设备，也可按 [Tailscale 指南](tailscale-setup.md#6-可选加固访问权限)在主机端撤销，使设备的配对凭据失效。关闭桌面端移动同步会停止接受新连接。要断开仍在运行的连接，请在主机上退出 Cove 或停止 `cove serve`。公开提交日志或截图前，请移除令牌、配对链接、私有路径和仓库内容。隐私相关问题可以发邮件到 [hi@mrong.me](mailto:hi@mrong.me?subject=Cove%20privacy%20question)。
