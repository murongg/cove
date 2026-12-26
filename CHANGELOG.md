# Changelog

All notable changes to Cove are documented in this file.

Each release across all tracks (`v*.*.*`, `ios-v*.*.*`, `android-v*.*.*`, and `mobile-v*.*.*`) prepends its entry here in a dedicated `chore(release): <tag>` commit before tagging.

## v0.59.0 (2026-12-26)

Changes since `v0.58.1`.

- feat(desktop): show the running task count on the app icon (#426)
- feat(mobile): save and switch hosts from the sidebar (#425)
- fix(ui): preserve dollar signs in Markdown file links (#423)

## v0.58.1 (2026-12-26)

Changes since `v0.58.0`.

- fix(bots): include quoted Feishu messages in bot requests (#422)
- fix(agent): finish Claude turns after mid-turn steers (#421)
- fix(diff): repaint immediately on Select All and eliminate exponential Markdown lookup (#420)
- fix(sidebar): hide empty projects and sections in status filters (#416)
- fix(quota): run host quota probes concurrently and honor Claude settings env (#415)

## v0.58.0 (2026-12-25)

Changes since `v0.57.0`.

- fix(agent): read unified Grok Build quota via CLI usage command (#414)
- feat(editor): open VS Code worktrees in native macOS window tabs (#413)
- feat(ui): move sessions across projects, worktrees, and quick chats (#412)
- fix(agent,ui): preload Claude slash commands before first turn (#410)
- fix(ui,agent): add slash command and @ mention menus to bot composers (#411)
- fix(ui): trigger slash command menu at cursor across multiline and inline input (#409)
- fix(windows): prevent background git and CLI helpers from opening console windows (#408)
- fix(agent): report Claude context usage from last API call (#407)
- feat(chat): support multiple quotes in a reply (#400)
- fix(ui): open HTML file links externally (#398)

## mobile-v0.9.0 (2026-12-24)

### iOS

Changes since `mobile-v0.8.1`.

- perf(mobile): paginate chat history and compress snapshots (#396)
- fix(git): preserve Jujutsu bookmarks in PR workflows (#395)
- fix(ui): move input predictions to Chat settings (#379)

### Android

Changes since `mobile-v0.8.1`.

- perf(mobile): paginate chat history and compress snapshots (#396)
- fix(git): preserve Jujutsu bookmarks in PR workflows (#395)
- fix(android): coalesce SSE notification intents with refresh (#386)
- fix(android): reject malformed pairing QR percent escapes (#385)
- fix(ui): move input predictions to Chat settings (#379)

## v0.57.0 (2026-12-24)

Changes since `v0.56.0`.

- perf(mobile): paginate chat history and compress snapshots (#396)
- fix(git): preserve Jujutsu bookmarks in PR workflows (#395)
- fix(chat): simplify background tasks and confirm OpenCode exits (#394)
- fix(ui): restore desktop panel sizes across restarts (#393)
- feat(agents): show progress for parallel CLI updates (#392)

## v0.56.0 (2026-12-23)

Changes since `v0.55.1`.

- feat(chat): copy images and click to dismiss previews (#389)
- fix(ui): show Codex predictions promptly and after background replies (#388)
- fix(desktop): focus window on Dock reactivation (#387)
- fix(android): coalesce SSE notification intents with refresh (#386)
- fix(android): reject malformed pairing QR percent escapes (#385)
- fix(zcode): validate live model registry and unify agent sign-in (#380)
- fix(ui): move input predictions to Chat settings (#379)

## mobile-v0.8.1 (2026-12-23)

### iOS

Changes since `mobile-v0.8.0`.

- fix(bots,mobile): resolve audited mobile Bot bugs across Go backend, iOS, and Android (#378)
- fix(mobile,bots): clear bot composers on send and sync resident bot runs to desktop (#377)
- fix(bots): reload updated MCP servers without restarting (#371)
- ci: run UI tests in parallel and wait for remote queue completion (#366)
- feat(bots): add six MCP connector presets and group apps by use case (#361)
- fix(chat): render Codex annotations and preserve ACP resources (#360)
- feat(chat): show session timers above the composer (#344)
- feat(desktop): add Trackdock usage statistics with an opt-out (#343)
- fix(zcode): distinguish model sources and prefer configured Coding Plans (#340)
- fix(bots): overhaul auto memory distillation, tidy catch-up, and idle auto-reset (#337)
- feat(git,ui): support composite virtual worktrees for multi-repo workspaces (#332)
- feat(ui): forward messages between local and connected sessions (#319)
- feat(bots): support message queuing and steering for local and remote bots (#307)

### Android

Changes since `mobile-v0.8.0`.

- fix(bots,mobile): resolve audited mobile Bot bugs across Go backend, iOS, and Android (#378)
- fix(mobile,bots): clear bot composers on send and sync resident bot runs to desktop (#377)
- fix(bots): reload updated MCP servers without restarting (#371)
- ci: run UI tests in parallel and wait for remote queue completion (#366)
- feat(bots): add six MCP connector presets and group apps by use case (#361)
- fix(chat): render Codex annotations and preserve ACP resources (#360)
- feat(chat): show session timers above the composer (#344)
- feat(desktop): add Trackdock usage statistics with an opt-out (#343)
- fix(zcode): distinguish model sources and prefer configured Coding Plans (#340)
- fix(bots): overhaul auto memory distillation, tidy catch-up, and idle auto-reset (#337)
- feat(git,ui): support composite virtual worktrees for multi-repo workspaces (#332)
- feat(ui): forward messages between local and connected sessions (#319)
- feat(bots): support message queuing and steering for local and remote bots (#307)

## v0.55.1 (2026-12-23)

Changes since `v0.55.0`.

- fix(bots,mobile): resolve audited mobile Bot bugs across Go backend, iOS, and Android (#378)
- fix(mobile,bots): clear bot composers on send and sync resident bot runs to desktop (#377)
- fix(ui): show compact Codex plugin and app mentions in the composer (#376)

## v0.55.0 (2026-12-22)

Changes since `v0.54.0`.

- fix(codex): query installed plugins for @ mentions (#375)
- feat(ui): add opt-in input predictions for Codex and Claude Code (#374)

## v0.54.0 (2026-12-22)

Changes since `v0.53.0`.

- fix(bots): reload updated MCP servers without restarting (#371)
- fix(bots): allow customizing stdio MCP args and fix env forwarding (#373)
- feat(ui): support file drag-and-drop in bot and remote composers (#372)
- fix(ui): keep focus while typing in the add apps modal (#370)

## v0.53.0 (2026-12-22)

Changes since `v0.52.0`.

- feat(bots): edit and retry the last chat turn without losing drafts (#368)
- ci: run UI tests in parallel and wait for remote queue completion (#366)
- feat(chat): animate outgoing bubbles in desktop chats and bots (#369)
- fix(ui): preserve local file links in chat and previews (#365)
- test(ui): wait for the completed memory distillation label
- test(ui): wait for bot goal and queue updates before asserting
- fix(bots): sync external Markdown edits without replacing drafts

## v0.52.0 (2026-12-22)

Changes since `v0.51.0`.

- feat(bots): open a local bot folder from the sidebar context menu (#364)
- feat(chat): add an @ menu for workspace files and agent tools (#363)
- fix(ui): align leading icons with the first line of multiline text (#362)
- feat(bots): add six MCP connector presets and group apps by use case (#361)
- fix(chat): render Codex annotations and preserve ACP resources (#360)

## v0.51.0 (2026-12-22)

Changes since `v0.50.0`.

- fix(ui): prevent pairing code regeneration loops in remote settings (#359)
- feat(chat): show session timers above the composer (#344)
- feat(analytics): count new and daily active chats without sending IDs (#358)
- fix(agent): keep sessions attached until background work finishes (#346)
- feat(ui): search models by name or ID in the model picker (#352)

## v0.50.0 (2026-12-22)

Changes since `v0.49.0`.

- feat(desktop): add Trackdock usage statistics with an opt-out (#343)
- fix(zcode): distinguish model sources and prefer configured Coding Plans (#340)
- fix(ui): prevent composer from clipping last-line descenders (#342)
- fix(git,ui): skip nested linked worktrees and reconcile on parent deletion (#341)

## v0.49.0 (2026-12-21)

Changes since `v0.48.0`.

- feat(ui): quote and annotate selections in Markdown preview and diff panels (#338)
- fix(bots): isolate composer drafts and attachments per conversation (#334)
- fix(bots): overhaul auto memory distillation, tidy catch-up, and idle auto-reset (#337)
- fix(bots): capture and expand tool call output in bot worklog (#336)
- fix(ui): render checkerboard backdrop and border for transparent inline images (#335)
- fix(ui): align remote bots sidebar and header with window title bar insets (#333)
- feat(git,ui): support composite virtual worktrees for multi-repo workspaces (#332)
- perf(ui): remove message search, turn checkpoints and port polling (#331)

## v0.48.0 (2026-12-21)

Changes since `v0.47.0`.

- feat(usage): group tokens and reported costs by project, model or day (#321)
- feat(ui): forward messages between local and connected sessions (#319)
- feat(git): manage colocated Jujutsu workspaces with jj (#318)
- feat(ui): search session messages from the command palette (#317)
- feat(sidebar): show running sessions in collapsed projects and worktrees (#327)
- feat(git): select files in the desktop commit dialog (#316)
- feat(ui): preview and restore worktree checkpoints from chat turns (#315)

## v0.47.0 (2026-12-21)

Changes since `v0.46.1`.

- feat(ui): show local worktree ports and conflicts in the terminal (#320)
- feat(inbox): organize local sessions on a task board (#314)
- feat(chat): quote selected text in desktop agent and bot replies (#322)
- feat(ui): recognize Feishu and common engineering platform links (#312)

## v0.46.1 (2026-12-20)

Changes since `v0.46.0`.

- fix(agent,ui): eliminate stalls when stopping active sessions (#310)
- docs(readme): refresh banner-v3 and add Bots showcase (#309)
- fix(ui): tick running status pill elapsed time every second (#308)

## v0.46.0 (2026-12-19)

Changes since `v0.45.0`.

- fix(quota): prefer ZCode plan accounts over generic API rules (#306)
- feat(bots): support message queuing and steering for local and remote bots (#307)

## mobile-v0.8.0 (2026-12-19)

### iOS

Changes since `mobile-v0.7.0`.

- feat(files): support chat file preview and download across all platforms (#305)
- feat(remote,desktop): complete remote terminals, scoped auth, workspace tools, and cross-host tabs (#304)
- feat(bots): render bot output stream as an interleaved chat-style timeline (#302)
- feat(bots): support multiple custom MCP connectors per bot (#300)
- perf(remote,mobile): add thumbnail delivery, image dimensions, disk cache, and multipart uploads (#289)
- fix(bots): preserve interleaved worklog order and add bottom collapse control (#288)
- fix(bots): apply tool update metadata so OpenCode worklog shows commands (#287)
- fix(bots): show context reset divider and configurable memory distillation (#284)
- fix(ui): list remote host available agents when creating a remote bot (#283)

### Android

Changes since `mobile-v0.7.0`.

- feat(files): support chat file preview and download across all platforms (#305)
- feat(remote,desktop): complete remote terminals, scoped auth, workspace tools, and cross-host tabs (#304)
- feat(bots): render bot output stream as an interleaved chat-style timeline (#302)
- feat(bots): support multiple custom MCP connectors per bot (#300)
- perf(remote,mobile): add thumbnail delivery, image dimensions, disk cache, and multipart uploads (#289)
- fix(bots): preserve interleaved worklog order and add bottom collapse control (#288)
- fix(bots): apply tool update metadata so OpenCode worklog shows commands (#287)
- fix(bots): show context reset divider and configurable memory distillation (#284)
- fix(ui): list remote host available agents when creating a remote bot (#283)

## v0.45.0 (2026-12-19)

Changes since `v0.44.0`.

- feat(files): support chat file preview and download across all platforms (#305)
- feat(remote,desktop): complete remote terminals, scoped auth, workspace tools, and cross-host tabs (#304)

## v0.44.0 (2026-12-18)

Changes since `v0.43.0`.

- fix(bots): resolve MCP OAuth off the UI thread and circuit-break invalid refresh tokens (#303)
- fix(quota): support ZCode OS keychain, OAuth, team/start plans, and provider rules (#301)
- feat(bots): render bot output stream as an interleaved chat-style timeline (#302)

## v0.43.0 (2026-12-18)

Changes since `v0.42.1`.

- feat(bots): support multiple custom MCP connectors per bot (#300)
- fix(quota): support ZCode v2 credentials, team plans, and clearer status (#298)
- fix(git): prefer current branch or jj bookmark over origin/HEAD (#297)
- fix(pi): map ask_user_question Type something sentinel to inline Other input (#296)
- fix(agent): extract command or code snippet for OpenCode Code Mode execute calls (#295)
- test(bots,ui): eliminate async races in silent delivery and CLI probe tests (#290)
- perf(remote,mobile): add thumbnail delivery, image dimensions, disk cache, and multipart uploads (#289)

## v0.42.1 (2026-12-17)

Changes since `v0.42.0`.

- fix(bots): preserve interleaved worklog order and add bottom collapse control (#288)
- fix(bots): apply tool update metadata so OpenCode worklog shows commands (#287)

## v0.42.0 (2026-12-17)

Changes since `v0.41.0`.

- fix(bots): show context reset divider and configurable memory distillation (#284)
- fix(ui): list remote host available agents when creating a remote bot (#283)
- fix(ui): keep bot worklog toggle mounted during streaming to stop hover flicker (#282)
- fix(updater): fall back to OS system proxy settings for in-app updates (#281)

## mobile-v0.7.0 (2026-12-17)

### iOS

Changes since `ios-v0.6.0`.

- feat(mobile): add Bots workspace for iOS and Android (#237)
- fix(updater): prevent silent macOS update rollback on busy or detaching service (#269)
- perf(mobile): cache decoded chat images and optimize scrolling (#265)
- feat(bots): add silent-when-OK automation toggle and strip pre-tool narration (#264)
- fix(ui): preserve project names across repository scans (#258)
- fix(updater): wait for the resident service before replacing Cove on macOS (#260)
- fix(agent): harden agent event lifecycle, bot streams, and cancellation hygiene (#253)
- fix(bots): surface connector, scheduler, MCP errors and add remote auth recovery (#254)
- fix(agent): harden ACP provider mode resolution, TUI guards, and remote sync (#247)
- fix(bots): fix group approvals, provider auto-allow, card metadata, and hook deadlocks (#252)
- fix(bots): bridge desktop-attached resident repos, approvals, and workspace sync (#248)
- fix(bots): forward resident launchd env and lock secrets, shim, and scheduler lease (#245)
- fix(bots): sync resident channels and authorize imported bot senders (#243)
- fix(agent): preserve workspace modes across resumed and remote sessions (#242)
- fix(bots): support live and asynchronous questions in bot chats (#238)
- feat(bots): preview, search and edit long-term memories (#233)
- feat(settings): add an option to prevent sleep during agent tasks (#231)
- feat(bots): add long-term goals with adaptive research plans (#229)
- feat(bots): expand desktop editors and preserve multiline memories (#227)
- feat(bots): support local CLI mode for CLI-capable app connectors (#221)
- fix(bots): distinguish linked repositories with the same name (#216)
- feat(remote,bots): manage and chat with remote cove-serve bots from desktop (#210)
- feat(bots): add local-first persistent AI bots, automations, connectors, and groups (#209)
- feat(desktop): connect to remote Cove workspaces (#203)
- fix(remote): close stopRequested before flushing /stop response (#204)
- feat(sync): add one-way read-only pull from Orca and T3 Code (#199)
- feat(core): share a resident cove serve process across desktop and headless sessions (#195)
- perf(desktop): eliminate UI-thread I/O stalls, subprocess storms, and cache leaks (#189)
- perf(desktop): optimize streaming hot paths, signal fanout, and list virtualization (#190)
- perf(desktop): reduce rendering and memory costs in large workspaces (#155)

### Android

Changes since `android-v0.6.0`.

- feat(mobile): add Bots workspace for iOS and Android (#237)
- fix(updater): prevent silent macOS update rollback on busy or detaching service (#269)
- perf(mobile): cache decoded chat images and optimize scrolling (#265)
- feat(bots): add silent-when-OK automation toggle and strip pre-tool narration (#264)
- fix(ui): preserve project names across repository scans (#258)
- fix(updater): wait for the resident service before replacing Cove on macOS (#260)
- fix(agent): harden agent event lifecycle, bot streams, and cancellation hygiene (#253)
- fix(bots): surface connector, scheduler, MCP errors and add remote auth recovery (#254)
- fix(agent): harden ACP provider mode resolution, TUI guards, and remote sync (#247)
- fix(bots): fix group approvals, provider auto-allow, card metadata, and hook deadlocks (#252)
- fix(bots): bridge desktop-attached resident repos, approvals, and workspace sync (#248)
- fix(bots): forward resident launchd env and lock secrets, shim, and scheduler lease (#245)
- fix(bots): sync resident channels and authorize imported bot senders (#243)
- fix(agent): preserve workspace modes across resumed and remote sessions (#242)
- fix(bots): support live and asynchronous questions in bot chats (#238)
- feat(bots): preview, search and edit long-term memories (#233)
- feat(settings): add an option to prevent sleep during agent tasks (#231)
- feat(bots): add long-term goals with adaptive research plans (#229)
- feat(bots): expand desktop editors and preserve multiline memories (#227)
- feat(bots): support local CLI mode for CLI-capable app connectors (#221)
- fix(bots): distinguish linked repositories with the same name (#216)
- feat(remote,bots): manage and chat with remote cove-serve bots from desktop (#210)
- feat(bots): add local-first persistent AI bots, automations, connectors, and groups (#209)
- feat(desktop): connect to remote Cove workspaces (#203)
- fix(remote): close stopRequested before flushing /stop response (#204)
- feat(sync): add one-way read-only pull from Orca and T3 Code (#199)
- feat(core): share a resident cove serve process across desktop and headless sessions (#195)
- perf(desktop): eliminate UI-thread I/O stalls, subprocess storms, and cache leaks (#189)
- perf(desktop): optimize streaming hot paths, signal fanout, and list virtualization (#190)
- perf(desktop): reduce rendering and memory costs in large workspaces (#155)

## v0.41.0 (2026-12-17)

Changes since `v0.40.0`.

- feat(mobile): add Bots workspace for iOS and Android (#237)
- fix(ui): preserve scroll position in bot chat and inspector across refreshes (#276)
- fix(ui): pin virtual transcript row width to prevent message overlap (#275)
- fix(ui): label detached-HEAD and Jujutsu worktrees in picker and pills (#274)
- fix(bots): echo Feishu WS ACK headers and deduplicate inbound events (#273)
- fix(updater): prevent silent macOS update rollback on busy or detaching service (#269)
- feat(ui): move agent update and install logs into a modal (#267)
- fix(ui): preserve scroll position when selecting a Bot template (#261)
- test(bots): drain background automation runs before TempDir cleanup (#266)
- perf(mobile): cache decoded chat images and optimize scrolling (#265)

## v0.40.0 (2026-12-17)

Changes since `v0.39.0`.

- feat(bots): add silent-when-OK automation toggle and strip pre-tool narration (#264)
- feat(bots): render friendly trigger headers for automated turns (#263)
- fix(sidebar): move pinned projects into the Pinned section (#262)

## v0.39.0 (2026-12-16)

Changes since `v0.38.1`.

- fix(extsync): filter Orca folders and skip broad repository scans (#257)
- fix(ui): label detached worktrees and persist custom names (#259)
- fix(ui): preserve project names across repository scans (#258)
- fix(updater): wait for the resident service before replacing Cove on macOS (#260)

## v0.38.1 (2026-12-16)

Changes since `v0.38.0`.

- fix(agent): harden agent event lifecycle, bot streams, and cancellation hygiene (#253)
- fix(ui): scope Markdown render context and Bot attachment lightbox/thumbnails (#256)
- fix(bots): surface connector, scheduler, MCP errors and add remote auth recovery (#254)
- fix(agent): harden ACP provider mode resolution, TUI guards, and remote sync (#247)
- fix(bots): fix group approvals, provider auto-allow, card metadata, and hook deadlocks (#252)
- fix(ui): isolate remote bots markdown, worklog toggle, and workspace shortcuts (#255)
- fix(bots): bridge desktop-attached resident repos, approvals, and workspace sync (#248)
- fix(agent): harden ACP reasoning effort validation and read-only mode safety (#246)
- fix(bots): forward resident launchd env and lock secrets, shim, and scheduler lease (#245)

## v0.38.0 (2026-12-16)

Changes since `v0.37.0`.

- fix(bots): sync resident channels and authorize imported bot senders (#243)
- fix(bots): open file links from the correct working directory (#244)
- fix(agent): preserve workspace modes across resumed and remote sessions (#242)
- fix(bots): support live and asynchronous questions in bot chats (#238)
- fix(agent): prevent OpenCode plan fallback to writable modes
- fix(agent): use OpenCode modes advertised over ACP

## v0.37.0 (2026-12-15)

Changes since `v0.36.0`.

- feat(bots): preview, search and edit long-term memories (#233)
- fix(bots): use a maximize icon for the editor expand button (#232)
- feat(settings): add an option to prevent sleep during agent tasks (#231)
- fix(bots): make the right inspector resizable (#230)

## v0.36.0 (2026-12-15)

Changes since `v0.35.0`.

- feat(bots): add long-term goals with adaptive research plans (#229)
- fix(bots): send Composio MCP API keys via x-api-key header and connect.composio.dev/mcp (#228)
- feat(bots): add Neon/Netlify CLI aliases and Atlassian acli local CLI support (#226)
- feat(bots): add Datadog regional MCP endpoint presets (US1/US3/US5/EU1/AP1) (#225)
- feat(bots): add Cloudflare official multi-MCP server presets (#224)
- feat(bots): expand desktop editors and preserve multiline memories (#227)
- feat(bots): support Google multi-MCP endpoints, multi-CLI selection, and fix signed-out CLI probe (#223)

## v0.35.0 (2026-12-15)

Changes since `v0.34.0`.

- fix(sidebar): remove empty missing worktrees on refresh (#222)
- feat(bots): support local CLI mode for CLI-capable app connectors (#221)
- feat(bots): show direct configuration URLs on connector setup pages (#220)
- fix(git): skip prunable worktrees during workspace discovery (#219)

## v0.34.0 (2026-12-15)

Changes since `v0.33.0`.

- feat(sidebar): pin projects to the top of the Projects section (#218)
- feat(desktop): import history from agent profiles and support OpenCode, Hermes and ZCode (#214)
- fix(bots): distinguish linked repositories with the same name (#216)
- fix(ui): standardize desktop action icons with Lucide (#217)
- feat(bots): expand template library with 16 mainstream everyday, writing, learning, and life templates (#213)
- fix(bots): scope project selection to the chosen host (#215)
- fix(bots): clear project grants when opening a new remote bot form (#212)
- fix(bots): add interactive project picker and folder browser for linking repositories (#211)

## v0.33.0 (2026-12-15)

Changes since `v0.32.0`.

- feat(remote,bots): manage and chat with remote cove-serve bots from desktop (#210)
- feat(bots): add local-first persistent AI bots, automations, connectors, and groups (#209)

## v0.32.0 (2026-12-14)

Changes since `v0.31.1`.

- feat(desktop): import local agent sessions into Chats (#207)
- feat(desktop): connect to remote Cove workspaces (#203)

## v0.31.1 (2026-12-14)

Changes since `v0.31.0`.

- fix(ui): increase top padding on settings content view (#205)
- fix(remote): close stopRequested before flushing /stop response (#204)
- fix(agent,ui): persist and recover TUI sessions across updates and restarts (#202)
- fix(ui): make left sidebar resizable across all navigation pages (#201)
- fix(ui): place navigation rail tooltips to the right of the rail (#200)

## v0.31.0 (2026-12-14)

Changes since `v0.30.0`.

- feat(sync): add one-way read-only pull from Orca and T3 Code (#199)
- feat(core): share a resident cove serve process across desktop and headless sessions (#195)
- fix(agent,ui): harden TUI history sync concurrency, performance, and deduplication (#198)
- fix(desktop): resolve batch diff drain deadlock, sidebar avatar staleness, quickSig gaps, and UI polish (#197)
- docs(readme): refresh the banner for the new desktop layout (#196)
- fix(ui): resolve desktop layout, overlay, shortcut, design-system, and i18n issues (#191)
- feat(ui,agent): sync TUI conversation history back into Chat view (#194)
- perf(desktop): eliminate UI-thread I/O stalls, subprocess storms, and cache leaks (#189)
- perf(desktop): optimize streaming hot paths, signal fanout, and list virtualization (#190)

## v0.30.0 (2026-12-14)

Changes since `v0.29.3`.

- feat(ui): add navigation rail layout, Agents view, session inbox, and chrome polish (#188)
- fix(agent): retry Antigravity ACP model setup on transient catalog failures (#187)
- feat(ui): add Chat settings section with hook output toggle (#184)

## v0.29.3 (2026-12-13)

Changes since `v0.29.2`.

- fix(agent): isolate Codex child thread notifications (#183)
- fix(agent): keep ZCode sessions alive for background subagents (#182)

## v0.29.2 (2026-12-13)

Changes since `v0.29.1`.

- fix(agent): respect OpenCode model reasoning options (#181)
- fix(agent): avoid guessed reasoning levels for custom Droid models (#180)
- fix(agent): only offer Kimi reasoning levels reported by the CLI (#179)
- fix(agent): preserve ZCode reasoning levels on model selection (#178)

## v0.29.1 (2026-12-13)

Changes since `v0.29.0`.

- fix(agent): harden ACP effort resolution, file URIs, and strict-schema fallbacks (#176)
- fix(agent): do not send Antigravity Orchestrator variants as reasoning effort (#174)
- fix(agent): use DSH-supported reasoning effort levels instead of xhigh (#175)
- fix(agent): avoid sending mode IDs to incompatible ACP mode config options (#173)
- fix(agent): conform ZCode app-server requests to strict schema (#172)

## v0.29.0 (2026-12-13)

Changes since `v0.28.0`.

- fix(ui): render Markdown images inside mixed paragraphs (#171)
- fix(ui): place last user message actions below the bubble (#170)
- feat(settings): add one-click CLI installation in Agents settings (#169)
- feat(ui): show Droid token multipliers in model pickers (#168)

## v0.28.0 (2026-12-12)

Changes since `v0.27.0`.

- fix(ui): keep quota summary labels on one line (#166)
- fix(ui): preserve icons and shortcuts in narrow menu rows (#165)
- fix(agent): retain the original error when a runner fails to start (#164)
- fix(ui): share sidebar and diff actions across workspace controls (#163)
- fix(i18n): localize agent switch accessibility labels (#162)
- fix(ui): use design weights for the Markdown preview toggle (#161)
- fix(ui): use the two-column model picker in new chats (#160)
- feat(chat): add goal mode across coding agents (#157)

## v0.27.0 (2026-12-12)

Changes since `v0.26.0`.

- fix(handoff): prioritize useful context and avoid duplicate history (#158)
- fix(ui): use brand colors for desktop agent icons (#156)
- perf(desktop): reduce rendering and memory costs in large workspaces (#155)
- feat(agent): support GitHub Copilot CLI, Qwen Code, Kiro and Cline (#154)
- fix(chat): keep activity from splitting streamed replies (#153)
- fix(desktop): notify users when agents ask questions (#152)
- fix(ui): preserve active chat sessions when switching to TUI (#151)

## v0.26.0 (2026-12-12)

Changes since `v0.25.0`.

- fix(sidebar): remember visibility and collapsed groups across restarts (#150)
- feat(agent): support the legacy Cursor Agent CLI over ACP (#149)
- feat(desktop): add per-chat speed controls for Codex, Claude and Hermes (#148)
- fix(ui): prevent model picker flicker when switching agents (#147)

## android-v0.6.0 (2026-12-12)

Changes since `android-v0.5.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- fix(agent): handle interactive questions across ACP and Pi (#133)
- feat(desktop): track GitHub PRs by worktree and CI results by chat (#129)
- feat(agent): use native session titles across Cove (#128)
- feat(desktop): add a setting for background chat tasks (#111)
- fix(codex): preserve Markdown lists in chat (#114)
- fix(remote): keep non-Git workspaces compatible with older iOS (#112)
- feat(agent): support all agent CLIs in WSL (#109)
- feat(remote): support custom external URL and port forwarding in Remote & Mobile settings (#102)
- feat(desktop): keep macOS agent chats running after quit (#105)
- feat(agent): add Oh My Pi and CodeBuddy support (#92)
- feat(agent): add Factory Droid (droid) support (#98)
- feat(remote): add self-hosted relay server, reverse tunnel, and Remote & Mobile settings (#93)
- feat(ui,git,core): support non-Git and multi-repo workspace folders (#94)

## ios-v0.6.0 (2026-12-12)

Changes since `ios-v0.5.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- fix(agent): handle interactive questions across ACP and Pi (#133)
- feat(desktop): track GitHub PRs by worktree and CI results by chat (#129)
- feat(agent): use native session titles across Cove (#128)
- fix(ios): keep Live Activities in sync and recover after dismissal (#123)
- feat(desktop): add a setting for background chat tasks (#111)
- fix(codex): preserve Markdown lists in chat (#114)
- fix(remote): keep non-Git workspaces compatible with older iOS (#112)
- feat(agent): support all agent CLIs in WSL (#109)
- feat(remote): support custom external URL and port forwarding in Remote & Mobile settings (#102)
- feat(desktop): keep macOS agent chats running after quit (#105)
- feat(agent): add Oh My Pi and CodeBuddy support (#92)
- feat(agent): add Factory Droid (droid) support (#98)
- feat(remote): add self-hosted relay server, reverse tunnel, and Remote & Mobile settings (#93)
- feat(ui,git,core): support non-Git and multi-repo workspace folders (#94)

## v0.25.0 (2026-12-12)

Changes since `v0.24.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- feat(release): require changelog commit before tagging releases (#136)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- fix(agent,ui): merge ACP free-form companion fields and collapse answered question cards (#142)
- feat(ui): add a searchable agent picker for new workspace chats (#143)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- feat(chat): show tool outcomes, retries and expandable command output (#138)
- feat(chat): edit and resend the last user message (#141)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- feat(desktop): add cross-agent handoff, review and verification (#134)
- fix(agent): handle interactive questions across ACP and Pi (#133)
