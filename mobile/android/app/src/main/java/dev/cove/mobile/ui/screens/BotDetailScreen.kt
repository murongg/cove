package dev.cove.mobile.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.model.*
import dev.cove.mobile.store.*
import dev.cove.mobile.ui.components.*
import dev.cove.mobile.ui.sheets.AddBotMemorySheet
import dev.cove.mobile.ui.sheets.DispatchWorkerSheet
import dev.cove.mobile.ui.sheets.NewBotGoalSheet
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun BotDetailScreen(
    store: CoveStore,
    state: CoveUiState,
    botId: String,
    initialTab: BotDetailTab = BotDetailTab.CHAT,
    initialChatId: String? = null
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    val bot = state.bot(botId)

    var activeTab by remember(botId) { mutableStateOf(initialTab) }
    var activeChatId by remember(botId) { mutableStateOf(initialChatId ?: bot?.chats?.firstOrNull()?.id.orEmpty()) }
    var configSection by remember(botId) { mutableStateOf(BotConfigSection.CONNECTORS) }
    var memFileTab by remember(botId) { mutableStateOf(BotMemoryFileTab.MEMORY) }
    var expandedWorklogs by remember(botId) { mutableStateOf(setOf<String>()) }
    var draftText by remember(botId) { mutableStateOf("") }
    var soulDraft by remember(botId) { mutableStateOf(bot?.soul.orEmpty()) }
    var heartbeatDraft by remember(botId) { mutableStateOf(bot?.heartbeat.orEmpty()) }
    var showDispatchWorker by remember { mutableStateOf(false) }
    var showNewGoal by remember { mutableStateOf(false) }
    var showAddMemory by remember { mutableStateOf(false) }
    var confirmDelete by remember { mutableStateOf(false) }

    LaunchedEffect(bot?.chats?.size) {
        if (activeChatId.isEmpty() && bot != null) {
            activeChatId = bot.chats.firstOrNull()?.id.orEmpty()
        }
    }

    if (bot == null) {
        Box(Modifier.fillMaxSize().background(pal.background), contentAlignment = Alignment.Center) {
            Text(l10n.t("bots.notFound"), color = pal.textMuted)
        }
        return
    }

    val running = state.isBotRunning(bot)
    val workCount = bot.pendingItems.size + bot.workers.size
    val statusDot = when {
        bot.paused -> pal.borderStrong
        bot.pendingItems.isNotEmpty() -> pal.warning
        running -> pal.success
        else -> pal.borderStrong
    }
    val statusText = when {
        bot.paused -> l10n.t("bots.statusPaused")
        running -> l10n.t("bots.statusRunning")
        else -> l10n.t("bots.statusIdle")
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(if (activeTab == BotDetailTab.CHAT) pal.background else pal.stage)
    ) {
        // Header + 3-segment switcher
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .background(pal.background)
                .statusBarsPadding()
                .padding(horizontal = 14.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                IconButton(onClick = { store.closeBotRoute() }, modifier = Modifier.size(34.dp)) {
                    Icon(Icons.AutoMirrored.Rounded.ArrowBack, l10n.t("detail.back"), tint = pal.text)
                }
                BotMascotAvatar(avatarSpec = bot.avatar, size = 34.dp, paused = bot.paused)
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = bot.name,
                        fontSize = 15.sp,
                        fontWeight = FontWeight.SemiBold,
                        color = pal.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                        Box(Modifier.size(6.dp).clip(CircleShape).background(statusDot))
                        val modelSuffix = if (bot.model.isEmpty()) "" else " ${bot.model}"
                        Text(
                            text = "${bot.providerEnum.displayName}$modelSuffix · $statusText",
                            fontSize = 11.sp,
                            fontFamily = FontFamily.Monospace,
                            color = pal.textMuted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
                Box(
                    modifier = Modifier
                        .size(34.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(pal.surface)
                        .border(1.dp, pal.border, RoundedCornerShape(10.dp))
                        .clickable { scope.launch { store.toggleBotPause(bot.id) } },
                    contentAlignment = Alignment.Center
                ) {
                    Icon(
                        imageVector = if (bot.paused) Icons.Rounded.PlayArrow else Icons.Rounded.Pause,
                        contentDescription = l10n.t(if (bot.paused) "bots.resume" else "bots.pause"),
                        tint = pal.text,
                        modifier = Modifier.size(18.dp)
                    )
                }
            }

            CoveSegmented(
                options = BotDetailTab.entries,
                selected = activeTab,
                onSelect = { activeTab = it },
                labelOf = { tab ->
                    when (tab) {
                        BotDetailTab.CHAT -> l10n.t("bots.tabChat")
                        BotDetailTab.WORK -> if (workCount > 0) l10n.tf("bots.tabWorkCount", mapOf("count" to "$workCount")) else l10n.t("bots.tabWork")
                        BotDetailTab.CONFIG -> l10n.t("bots.tabConfig")
                    }
                }
            )
        }
        HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)

        when (activeTab) {
            BotDetailTab.CHAT -> {
                val chat = bot.chats.firstOrNull { it.id == activeChatId } ?: bot.chats.firstOrNull()
                val chatId = chat?.id.orEmpty()
                val isStreaming = state.isBotChatStreaming(bot.id, chatId)
                val listState = rememberLazyListState()

                // Horizontal channel lane strip
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(pal.stage)
                        .horizontalScroll(rememberScrollState())
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    bot.chats.forEach { lane ->
                        val selected = lane.id == chatId
                        BotLaneChip(
                            label = lane.title,
                            selected = selected,
                            onClick = { activeChatId = lane.id }
                        )
                    }
                    BotLaneChip(
                        label = "+ ${l10n.t("bots.newChat")}",
                        selected = false,
                        onClick = {
                            scope.launch {
                                store.createBotChat(bot.id)?.let { activeChatId = it.id }
                            }
                        }
                    )
                }
                HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)

                LazyColumn(
                    state = listState,
                    modifier = Modifier.weight(1f).fillMaxWidth().background(pal.background),
                    contentPadding = PaddingValues(14.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    if (chat != null && chat.channelLabel.isNotEmpty()) {
                        item(key = "origin-banner") {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(11.dp))
                                    .background(pal.surfaceMuted)
                                    .border(1.dp, pal.borderSubtle, RoundedCornerShape(11.dp))
                                    .padding(horizontal = 11.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text(
                                    text = chat.channelLabel,
                                    fontSize = 11.5.sp,
                                    color = pal.textSecondary,
                                    modifier = Modifier.weight(1f)
                                )
                                Box(
                                    modifier = Modifier
                                        .clip(CircleShape)
                                        .background(pal.successBg)
                                        .padding(horizontal = 7.dp, vertical = 3.dp)
                                ) {
                                    Text(l10n.t("bots.authorized"), fontSize = 10.sp, fontWeight = FontWeight.SemiBold, color = pal.success)
                                }
                            }
                        }
                    }

                    val msgs = chat?.messages.orEmpty()
                    if (msgs.isEmpty()) {
                        item(key = "empty-chat") {
                            Column(
                                modifier = Modifier.fillMaxWidth().padding(vertical = 40.dp, horizontal = 20.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                BotMascotAvatar(avatarSpec = bot.avatar, size = 52.dp, paused = bot.paused)
                                Text(bot.name, fontSize = 16.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                                if (bot.purpose.isNotEmpty()) {
                                    Text(bot.purpose, fontSize = 13.sp, color = pal.textSecondary)
                                }
                            }
                        }
                    } else {
                        items(msgs, key = { it.id }) { msg ->
                            BotChatMessageRow(
                                bot = bot,
                                msg = msg,
                                expanded = msg.id in expandedWorklogs,
                                onToggleWorklog = {
                                    expandedWorklogs = if (msg.id in expandedWorklogs) expandedWorklogs - msg.id else expandedWorklogs + msg.id
                                },
                                onOpenWorker = { wId -> store.openBotWorker(bot.id, wId, BotWorkerTab.DIFF) },
                                onResolveItem = { itemId, choice ->
                                    scope.launch { store.resolveBotItem(bot.id, itemId, choice) }
                                }
                            )
                        }
                    }
                }

                // Composer
                HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(pal.background)
                        .navigationBarsPadding()
                        .imePadding()
                        .padding(horizontal = 12.dp, vertical = 9.dp)
                ) {
                    val surfaceShape = RoundedCornerShape(20.dp)
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(surfaceShape)
                            .background(pal.surface)
                            .border(1.dp, pal.border, surfaceShape)
                            .padding(horizontal = 12.dp, vertical = 9.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Box {
                            if (draftText.isEmpty()) {
                                Text(
                                    text = l10n.tf("bots.composerPlaceholder", mapOf("name" to bot.name)),
                                    fontSize = 14.sp,
                                    color = pal.textMuted
                                )
                            }
                            BasicTextField(
                                value = draftText,
                                onValueChange = { draftText = it },
                                textStyle = TextStyle(fontSize = 14.sp, color = pal.text),
                                cursorBrush = SolidColor(pal.text),
                                maxLines = 4,
                                modifier = Modifier.fillMaxWidth()
                            )
                        }

                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            BotComposerChip(
                                label = l10n.t("bots.dispatchWorker"),
                                onClick = { showDispatchWorker = true }
                            )
                            BotComposerChip(
                                label = bot.permissionMode,
                                onClick = {
                                    activeTab = BotDetailTab.CONFIG
                                    configSection = BotConfigSection.SECURITY
                                }
                            )
                            Spacer(Modifier.weight(1f))
                            if (isStreaming) {
                                Box(
                                    modifier = Modifier
                                        .size(30.dp)
                                        .clip(CircleShape)
                                        .background(pal.danger)
                                        .clickable { scope.launch { store.cancelBotChat(bot.id, chatId) } },
                                    contentAlignment = Alignment.Center
                                ) {
                                    Icon(Icons.Rounded.Stop, l10n.t("detail.stop"), tint = pal.primaryText, modifier = Modifier.size(16.dp))
                                }
                            } else {
                                val canSend = draftText.isNotBlank() && chatId.isNotEmpty()
                                Box(
                                    modifier = Modifier
                                        .size(30.dp)
                                        .clip(CircleShape)
                                        .background(pal.primaryBg.copy(alpha = if (canSend) 1f else 0.35f))
                                        .clickable(enabled = canSend) {
                                            val text = draftText
                                            draftText = ""
                                            scope.launch { store.sendBotChatMessage(bot.id, chatId, text) }
                                        },
                                    contentAlignment = Alignment.Center
                                ) {
                                    Icon(Icons.Rounded.ArrowUpward, l10n.t("detail.send"), tint = pal.primaryText, modifier = Modifier.size(16.dp))
                                }
                            }
                        }
                    }
                }
            }

            BotDetailTab.WORK -> {
                val board = state.goalBoard(bot.id)
                val pct = (board.used.toFloat() / maxOf(board.limit, 1).toFloat()).coerceIn(0f, 1f)

                LazyColumn(
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                    contentPadding = PaddingValues(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    item { SectionTitleText(l10n.tf("bots.needsYouCount", mapOf("count" to "${bot.pendingItems.size}"))) }
                    if (bot.pendingItems.isEmpty()) {
                        item { BotInsetEmpty(l10n.t("bots.noNeedsYou")) }
                    } else {
                        items(bot.pendingItems, key = { it.id }) { item ->
                            BotNeedsYouCard(
                                bot = bot,
                                item = item,
                                showBotHeader = false,
                                onResolve = { choice -> scope.launch { store.resolveBotItem(bot.id, item.id, choice) } }
                            )
                        }
                    }

                    item {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            SectionTitleText(l10n.tf("bots.workersCount", mapOf("count" to "${bot.workers.size}")))
                            Spacer(Modifier.weight(1f))
                            Text(
                                "+ ${l10n.t("bots.dispatchWorker")}",
                                fontSize = 12.sp,
                                color = pal.textSecondary,
                                modifier = Modifier.clickable { showDispatchWorker = true }
                            )
                        }
                    }
                    if (bot.workers.isEmpty()) {
                        item { BotInsetEmpty(l10n.t("bots.noWorkers")) }
                    } else {
                        items(bot.workers, key = { it.id }) { wk ->
                            BotWorkerInlineCard(worker = wk, onClick = { store.openBotWorker(bot.id, wk.id, BotWorkerTab.DIFF) })
                        }
                    }

                    // Autonomous Goals Board
                    item {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            SectionTitleText(l10n.t("bots.goalsTitle"))
                            Spacer(Modifier.weight(1f))
                            Text(
                                "+ ${l10n.t("bots.newGoal")}",
                                fontSize = 12.sp,
                                color = pal.textSecondary,
                                modifier = Modifier.clickable { showNewGoal = true }
                            )
                        }
                    }
                    item {
                        val cardShape = RoundedCornerShape(16.dp)
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(cardShape)
                                .background(pal.surface)
                                .border(1.dp, pal.border, cardShape)
                                .padding(13.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(goalModeLabel(board.mode, l10n), fontSize = 12.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                                Spacer(Modifier.weight(1f))
                                Text(
                                    l10n.tf("bots.goalsBudget", mapOf("used" to "${board.used}", "limit" to "${board.limit}")),
                                    fontSize = 11.sp,
                                    fontFamily = FontFamily.Monospace,
                                    color = pal.textMuted
                                )
                            }
                            Box(Modifier.fillMaxWidth().height(5.dp).clip(CircleShape).background(pal.surfaceMuted)) {
                                Box(Modifier.fillMaxWidth(pct).fillMaxHeight().clip(CircleShape).background(pal.primaryBg))
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                listOf("passive", "suggest", "auto").forEach { mode ->
                                    val selected = board.mode == mode
                                    Box(
                                        modifier = Modifier
                                            .weight(1f)
                                            .height(30.dp)
                                            .clip(CircleShape)
                                            .background(if (selected) pal.primaryBg else pal.surfaceMuted)
                                            .clickable {
                                                scope.launch {
                                                    store.changeBotGoal(bot.id, BotGoalChange(action = "settings", mode = mode, limit = maxOf(1, board.limit)))
                                                }
                                            },
                                        contentAlignment = Alignment.Center
                                    ) {
                                        Text(
                                            text = goalModeLabel(mode, l10n),
                                            fontSize = 11.5.sp,
                                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                            color = if (selected) pal.primaryText else pal.textSecondary
                                        )
                                    }
                                }
                            }
                        }
                    }

                    items(board.goals, key = { it.id }) { goal ->
                        val cardShape = RoundedCornerShape(16.dp)
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(cardShape)
                                .background(pal.surface)
                                .border(1.dp, pal.border, cardShape)
                                .padding(13.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text(goal.objective, fontSize = 13.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text, modifier = Modifier.weight(1f))
                                val paused = goal.status == "paused"
                                Box(
                                    modifier = Modifier
                                        .clip(CircleShape)
                                        .background(if (paused) pal.surfaceMuted else pal.successBg)
                                        .padding(horizontal = 8.dp, vertical = 3.dp)
                                ) {
                                    Text(
                                        text = if (paused) l10n.t("bots.statusPaused") else l10n.t("bots.goalActive"),
                                        fontSize = 10.5.sp,
                                        fontWeight = FontWeight.SemiBold,
                                        color = if (paused) pal.textMuted else pal.success
                                    )
                                }
                            }
                            goal.journal.lastOrNull()?.progress?.takeIf { it.isNotEmpty() }?.let { prog ->
                                BotInsetEmpty(prog)
                            }
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                                val nextAction = if (goal.status == "paused") "resume" else "pause"
                                OutlinedButton(
                                    onClick = { scope.launch { store.changeBotGoal(bot.id, BotGoalChange(action = nextAction, id = goal.id)) } },
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)
                                ) {
                                    Text(l10n.t(if (goal.status == "paused") "bots.resume" else "bots.pause"), fontSize = 11.5.sp, color = pal.text)
                                }
                            }
                        }
                    }

                    // Automations
                    item { SectionTitleText(l10n.tf("bots.automationsCount", mapOf("count" to "${bot.automations.size}"))) }
                    if (bot.automations.isEmpty()) {
                        item { BotInsetEmpty(l10n.t("bots.noAutomations")) }
                    } else {
                        item {
                            val cardShape = RoundedCornerShape(16.dp)
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(cardShape)
                                    .background(pal.surface)
                                    .border(1.dp, pal.border, cardShape)
                            ) {
                                bot.automations.forEachIndexed { idx, auto ->
                                    Row(
                                        modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                                    ) {
                                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                                                BotMicroTag(auto.trigger)
                                                Text(auto.title, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            }
                                            Text(
                                                text = if (auto.lastRun.isEmpty()) auto.schedule else "${auto.schedule} · ${auto.lastRun}",
                                                fontSize = 11.sp,
                                                fontFamily = FontFamily.Monospace,
                                                color = pal.textMuted,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis
                                            )
                                        }
                                        Text(
                                            text = l10n.t("bots.runNow"),
                                            fontSize = 11.sp,
                                            fontWeight = FontWeight.SemiBold,
                                            color = pal.text,
                                            modifier = Modifier
                                                .clip(RoundedCornerShape(8.dp))
                                                .border(1.dp, pal.border, RoundedCornerShape(8.dp))
                                                .clickable { scope.launch { store.runBotAutomation(bot.id, auto.id, auto.title) } }
                                                .padding(horizontal = 8.dp, vertical = 5.dp)
                                        )
                                        Switch(
                                            checked = auto.enabled,
                                            onCheckedChange = { scope.launch { store.toggleBotAutomation(bot.id, auto.id) } }
                                        )
                                    }
                                    if (idx < bot.automations.lastIndex) {
                                        HorizontalDivider(Modifier.padding(horizontal = 14.dp), thickness = 1.dp, color = pal.borderSubtle)
                                    }
                                }
                            }
                        }
                    }

                    // Activity Log
                    if (bot.activity.isNotEmpty()) {
                        item { SectionTitleText(l10n.t("bots.activityTitle")) }
                        item {
                            val cardShape = RoundedCornerShape(16.dp)
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(cardShape)
                                    .background(pal.surface)
                                    .border(1.dp, pal.border, cardShape)
                                    .padding(13.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                bot.activity.take(8).forEach { act ->
                                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                            val dot = when (act.status) {
                                                "warn" -> pal.warning
                                                "error" -> pal.danger
                                                else -> pal.success
                                            }
                                            Box(Modifier.size(6.dp).clip(CircleShape).background(dot))
                                            Text(act.trigger, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, color = pal.text, modifier = Modifier.weight(1f))
                                            Text(act.timeText, fontSize = 10.5.sp, fontFamily = FontFamily.Monospace, color = pal.textMuted)
                                        }
                                        Text(act.summary, fontSize = 11.5.sp, color = pal.textSecondary, modifier = Modifier.padding(start = 12.dp))
                                    }
                                }
                            }
                        }
                    }
                }
            }

            BotDetailTab.CONFIG -> {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(pal.stage)
                        .horizontalScroll(rememberScrollState())
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    BotLaneChip(l10n.tf("bots.cfgConnectors", mapOf("count" to "${bot.connectors.size}")), configSection == BotConfigSection.CONNECTORS) { configSection = BotConfigSection.CONNECTORS }
                    BotLaneChip(l10n.t("bots.cfgMemory"), configSection == BotConfigSection.MEMORY) { configSection = BotConfigSection.MEMORY }
                    BotLaneChip(l10n.t("bots.cfgSecurity"), configSection == BotConfigSection.SECURITY) { configSection = BotConfigSection.SECURITY }
                }
                HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)

                LazyColumn(
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                    contentPadding = PaddingValues(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    when (configSection) {
                        BotConfigSection.CONNECTORS -> {
                            item { SectionTitleText(l10n.tf("bots.connectorsCount", mapOf("count" to "${bot.connectors.size}"))) }
                            if (bot.connectors.isEmpty()) {
                                item { BotInsetEmpty(l10n.t("bots.noConnectors")) }
                            } else {
                                item {
                                    val cardShape = RoundedCornerShape(16.dp)
                                    Column(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(cardShape)
                                            .background(pal.surface)
                                            .border(1.dp, pal.border, cardShape)
                                    ) {
                                        bot.connectors.forEachIndexed { idx, conn ->
                                            Row(
                                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp)
                                            ) {
                                                Box(
                                                    modifier = Modifier
                                                        .size(34.dp)
                                                        .clip(RoundedCornerShape(10.dp))
                                                        .background(pal.surfaceMuted),
                                                    contentAlignment = Alignment.Center
                                                ) {
                                                    Text(conn.shortMonogram, fontSize = 11.5.sp, fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace, color = pal.text)
                                                }
                                                Column(modifier = Modifier.weight(1f)) {
                                                    Text(conn.displayName, fontSize = 13.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                                                    if (conn.target.isNotEmpty()) {
                                                        Text(conn.target, fontSize = 11.sp, fontFamily = FontFamily.Monospace, color = pal.textMuted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                    }
                                                }
                                                Switch(
                                                    checked = conn.enabled,
                                                    onCheckedChange = { scope.launch { store.toggleBotConnector(bot.id, conn) } }
                                                )
                                            }
                                            if (idx < bot.connectors.lastIndex) {
                                                HorizontalDivider(Modifier.padding(horizontal = 14.dp), thickness = 1.dp, color = pal.borderSubtle)
                                            }
                                        }
                                    }
                                }
                            }
                            item { BotInsetEmpty(l10n.t("bots.keychainHint")) }
                        }

                        BotConfigSection.MEMORY -> {
                            item {
                                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                                    BotMemoryFileTab.entries.forEach { tab ->
                                        val label = if (tab == BotMemoryFileTab.MEMORY) "MEMORY.md (${bot.memories.size})" else tab.fileName
                                        BotLaneChip(label, memFileTab == tab) { memFileTab = tab }
                                    }
                                }
                            }
                            if (memFileTab == BotMemoryFileTab.MEMORY) {
                                if (bot.memories.isEmpty()) {
                                    item { BotInsetEmpty(l10n.t("bots.noMemories")) }
                                } else {
                                    item {
                                        val cardShape = RoundedCornerShape(16.dp)
                                        Column(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .clip(cardShape)
                                                .background(pal.surface)
                                                .border(1.dp, pal.border, cardShape)
                                        ) {
                                            bot.memories.forEachIndexed { idx, entry ->
                                                Row(
                                                    modifier = Modifier.fillMaxWidth().padding(12.dp),
                                                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                                                ) {
                                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                        Text(entry.date, fontSize = 10.5.sp, fontFamily = FontFamily.Monospace, color = pal.textMuted)
                                                        Text(entry.fact, fontSize = 12.5.sp, color = pal.text)
                                                    }
                                                    Text(
                                                        text = l10n.t("bots.forget"),
                                                        fontSize = 11.5.sp,
                                                        color = pal.danger,
                                                        modifier = Modifier.clickable { scope.launch { store.forgetBotMemory(bot.id, entry.id) } }
                                                    )
                                                }
                                                if (idx < bot.memories.lastIndex) {
                                                    HorizontalDivider(Modifier.padding(horizontal = 12.dp), thickness = 1.dp, color = pal.borderSubtle)
                                                }
                                            }
                                        }
                                    }
                                }
                                item {
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        CovePrimaryButton(
                                            text = "+ ${l10n.t("bots.addMemory")}",
                                            onClick = { showAddMemory = true },
                                            modifier = Modifier.weight(1f)
                                        )
                                        OutlinedButton(onClick = { scope.launch { store.tidyBotMemory(bot.id) } }) {
                                            Text(l10n.t("bots.tidyMemory"), color = pal.text, fontSize = 12.5.sp)
                                        }
                                    }
                                }
                            } else {
                                item {
                                    val value = if (memFileTab == BotMemoryFileTab.SOUL) soulDraft else heartbeatDraft
                                    OutlinedTextField(
                                        value = value,
                                        onValueChange = { if (memFileTab == BotMemoryFileTab.SOUL) soulDraft = it else heartbeatDraft = it },
                                        modifier = Modifier.fillMaxWidth().heightIn(min = 140.dp),
                                        textStyle = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 12.sp, color = pal.text)
                                    )
                                }
                                item {
                                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                                        CovePrimaryButton(
                                            text = l10n.t("bots.saveToHost"),
                                            onClick = {
                                                val patch = if (memFileTab == BotMemoryFileTab.SOUL) BotPatchDraft(soul = soulDraft) else BotPatchDraft(heartbeat = heartbeatDraft)
                                                scope.launch { store.patchBot(bot.id, patch, l10n.t("bots.toastSaved")) }
                                            }
                                        )
                                    }
                                }
                            }

                            item { SectionTitleText(l10n.t("bots.memoryUpkeep")) }
                            item {
                                val cardShape = RoundedCornerShape(16.dp)
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(cardShape)
                                        .background(pal.surface)
                                        .border(1.dp, pal.border, cardShape)
                                ) {
                                    BotUpkeepRow(l10n.t("bots.autoMemoryTitle"), l10n.t("bots.autoMemoryDesc"), bot.autoMemory) {
                                        scope.launch { store.patchBot(bot.id, BotPatchDraft(toggleUpkeep = "auto_memory")) }
                                    }
                                    HorizontalDivider(Modifier.padding(horizontal = 14.dp), thickness = 1.dp, color = pal.borderSubtle)
                                    BotUpkeepRow(l10n.t("bots.tidyUpTitle"), l10n.t("bots.tidyUpDesc"), bot.tidyUp) {
                                        scope.launch { store.patchBot(bot.id, BotPatchDraft(toggleUpkeep = "tidy_up")) }
                                    }
                                }
                            }
                        }

                        BotConfigSection.SECURITY -> {
                            val permModes = listOf("Ask for approval", "Accept edits", "Approve for me", "Full access")
                            item { SectionTitleText(l10n.t("bots.allowedReposTitle")) }
                            item {
                                val cardShape = RoundedCornerShape(16.dp)
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(cardShape)
                                        .background(pal.surface)
                                        .border(1.dp, pal.border, cardShape)
                                        .padding(13.dp),
                                    verticalArrangement = Arrangement.spacedBy(10.dp)
                                ) {
                                    Text(l10n.t("bots.allowedReposDesc"), fontSize = 12.sp, color = pal.textSecondary)
                                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                        state.availableBotRepos.forEach { repo ->
                                            val on = repo in bot.allowedRepos
                                            BotLaneChip(
                                                label = "${if (on) "✓" else "+"} $repo",
                                                selected = on,
                                                onClick = {
                                                    val next = if (on) bot.allowedRepos - repo else bot.allowedRepos + repo
                                                    scope.launch { store.patchBot(bot.id, BotPatchDraft(allowedRepos = next)) }
                                                }
                                            )
                                        }
                                    }
                                }
                            }

                            item { SectionTitleText(l10n.t("bots.permissionModeTitle")) }
                            item {
                                val cardShape = RoundedCornerShape(16.dp)
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(cardShape)
                                        .background(pal.surface)
                                        .border(1.dp, pal.border, cardShape)
                                        .padding(13.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp)
                                ) {
                                    permModes.chunked(2).forEach { rowModes ->
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            rowModes.forEach { mode ->
                                                val selected = bot.permissionMode.equals(mode, ignoreCase = true)
                                                val btnShape = RoundedCornerShape(10.dp)
                                                Box(
                                                    modifier = Modifier
                                                        .weight(1f)
                                                        .height(36.dp)
                                                        .clip(btnShape)
                                                        .background(if (selected) pal.primaryBg else pal.surface)
                                                        .then(if (selected) Modifier else Modifier.border(1.dp, pal.border, btnShape))
                                                        .clickable {
                                                            scope.launch { store.patchBot(bot.id, BotPatchDraft(permissionMode = mode), l10n.t("bots.toastPermUpdated")) }
                                                        },
                                                    contentAlignment = Alignment.Center
                                                ) {
                                                    Text(
                                                        text = mode,
                                                        fontSize = 12.sp,
                                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                                        color = if (selected) pal.primaryText else if (mode == "Full access") pal.danger else pal.text
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                            }

                            item {
                                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    OutlinedButton(
                                        onClick = { scope.launch { store.toggleBotPause(bot.id) } },
                                        modifier = Modifier.weight(1f)
                                    ) {
                                        Text(l10n.t(if (bot.paused) "bots.resume" else "bots.pause"), color = pal.text)
                                    }
                                    Box(
                                        modifier = Modifier
                                            .height(40.dp)
                                            .clip(RoundedCornerShape(11.dp))
                                            .background(pal.dangerBg)
                                            .clickable { confirmDelete = true }
                                            .padding(horizontal = 16.dp),
                                        contentAlignment = Alignment.Center
                                    ) {
                                        Text(l10n.t("bots.deleteBot"), fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = pal.danger)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (showDispatchWorker) {
        DispatchWorkerSheet(
            store = store,
            state = state,
            bot = bot,
            chatId = activeChatId,
            onDismiss = { showDispatchWorker = false }
        )
    }
    if (showNewGoal) {
        NewBotGoalSheet(store = store, bot = bot, onDismiss = { showNewGoal = false })
    }
    if (showAddMemory) {
        AddBotMemorySheet(store = store, bot = bot, onDismiss = { showAddMemory = false })
    }
    if (confirmDelete) {
        AlertDialog(
            onDismissRequest = { confirmDelete = false },
            title = { Text(l10n.tf("bots.deleteConfirmTitle", mapOf("name" to bot.name))) },
            text = { Text(l10n.t("bots.deleteConfirmDesc")) },
            confirmButton = {
                TextButton(onClick = {
                    confirmDelete = false
                    scope.launch { store.deleteBot(bot.id) }
                }) { Text(l10n.t("bots.deleteBot"), color = pal.danger) }
            },
            dismissButton = {
                TextButton(onClick = { confirmDelete = false }) { Text(l10n.t("common.cancel")) }
            }
        )
    }
}

@Composable
private fun BotChatMessageRow(
    bot: BotModel,
    msg: BotMessage,
    expanded: Boolean,
    onToggleWorklog: () -> Unit,
    onOpenWorker: (String) -> Unit,
    onResolveItem: (String, String) -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current

    if (msg.kind == "user") {
        Column(modifier = Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(3.dp)) {
            if (msg.sender.isNotEmpty() && msg.sender != "Owner") {
                Text("${msg.sender}${if (msg.timeText.isEmpty()) "" else " · ${msg.timeText}"}", fontSize = 10.5.sp, color = pal.textMuted)
            }
            Box(
                modifier = Modifier
                    .widthIn(max = 310.dp)
                    .clip(RoundedCornerShape(18.dp, 18.dp, 6.dp, 18.dp))
                    .background(pal.surfaceMuted)
                    .border(1.dp, pal.borderSubtle, RoundedCornerShape(18.dp, 18.dp, 6.dp, 18.dp))
                    .padding(horizontal = 13.dp, vertical = 10.dp)
            ) {
                Text(msg.text, fontSize = 14.sp, color = pal.text)
            }
        }
    } else {
        Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                BotMascotAvatar(avatarSpec = bot.avatar, size = 22.dp)
                Text(bot.name, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                if (msg.timeText.isNotEmpty()) {
                    Text(msg.timeText, fontSize = 10.5.sp, fontFamily = FontFamily.Monospace, color = pal.textMuted)
                }
            }

            if (msg.thinking.isNotEmpty() || msg.toolCalls.isNotEmpty()) {
                Row(
                    modifier = Modifier
                        .clip(RoundedCornerShape(9.dp))
                        .background(pal.surfaceMuted)
                        .clickable(onClick = onToggleWorklog)
                        .padding(horizontal = 9.dp, vertical = 5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp)
                ) {
                    Icon(
                        if (expanded) Icons.Rounded.ExpandMore else Icons.Rounded.ChevronRight,
                        null,
                        tint = pal.textSecondary,
                        modifier = Modifier.size(14.dp)
                    )
                    val dur = if (msg.durationLabel.isEmpty()) "" else "${msg.durationLabel} · "
                    Text("$dur${l10n.tf("bots.toolSteps", mapOf("count" to "${msg.toolCalls.size}"))}", fontSize = 11.5.sp, color = pal.textSecondary)
                }

                if (expanded) {
                    Column(
                        modifier = Modifier
                            .padding(start = 6.dp)
                            .border(0.dp, pal.borderStrong)
                            .padding(start = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        if (msg.thinking.isNotEmpty()) {
                            Text(msg.thinking, fontSize = 12.sp, color = pal.textMuted)
                        }
                        msg.toolCalls.forEach { tc ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(9.dp))
                                    .background(pal.surface)
                                    .border(1.dp, pal.borderSubtle, RoundedCornerShape(9.dp))
                                    .padding(horizontal = 9.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(7.dp)
                            ) {
                                Text(if (tc.done) "✓" else "…", color = if (tc.done) pal.success else pal.textMuted, fontWeight = FontWeight.Bold)
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(tc.label, fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                                    if (tc.command.isNotEmpty()) {
                                        Text(tc.command, fontSize = 10.5.sp, fontFamily = FontFamily.Monospace, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (msg.streaming && msg.text.isEmpty()) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    CircularProgressIndicator(modifier = Modifier.size(13.dp), strokeWidth = 1.6.dp, color = pal.textMuted)
                    Text(l10n.t("detail.working"), fontSize = 12.5.sp, color = pal.textMuted)
                }
            } else if (msg.text.isNotEmpty()) {
                CoveMarkdownView(markdown = msg.text)
            }

            if (msg.workerRef.isNotEmpty()) {
                bot.workers.firstOrNull { it.id == msg.workerRef }?.let { wk ->
                    BotWorkerInlineCard(worker = wk, onClick = { onOpenWorker(wk.id) })
                }
            }

            if (msg.itemRef.isNotEmpty()) {
                bot.items.firstOrNull { it.id == msg.itemRef }?.let { item ->
                    if (item.isPendingNeedsYou) {
                        BotNeedsYouCard(bot = bot, item = item, showBotHeader = false, onResolve = { onResolveItem(item.id, it) })
                    } else if (item.resolved.isNotEmpty()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(12.dp))
                                .background(pal.surfaceMuted)
                                .padding(horizontal = 11.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            Text("✓ #${item.num}", fontSize = 11.sp, fontWeight = FontWeight.SemiBold, color = pal.success)
                            Text(item.resolved, fontSize = 12.sp, color = pal.textSecondary)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun BotWorkerInlineCard(worker: BotWorker, onClick: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val shape = RoundedCornerShape(15.dp)
    val isReady = worker.status == "ready"
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(pal.surface)
            .border(1.dp, pal.border, shape)
            .clickable(onClick = onClick)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(7.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = "${worker.repoName} · ${worker.branch}",
                fontSize = 11.sp,
                fontFamily = FontFamily.Monospace,
                color = pal.textSecondary,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f)
            )
            Box(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(if (isReady) pal.successBg else pal.surfaceMuted)
                    .padding(horizontal = 8.dp, vertical = 3.dp)
            ) {
                Text(
                    text = if (isReady) l10n.t("status.ready") else l10n.t("status.running"),
                    fontSize = 10.5.sp,
                    fontWeight = FontWeight.SemiBold,
                    color = if (isReady) pal.success else pal.textSecondary
                )
            }
        }
        Text(worker.title, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
        if (worker.summary.isNotEmpty()) {
            Text(worker.summary, fontSize = 12.sp, color = pal.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            CoveDiffSquares(added = worker.added, deleted = worker.removed)
            Text("+${worker.added}", fontSize = 11.sp, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace, color = pal.success)
            Text("-${worker.removed}", fontSize = 11.sp, fontWeight = FontWeight.SemiBold, fontFamily = FontFamily.Monospace, color = pal.danger)
            Spacer(Modifier.weight(1f))
            Text(l10n.t("detail.reviewDiff"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
        }
    }
}

@Composable
internal fun BotLaneChip(label: String, selected: Boolean, onClick: () -> Unit) {
    val pal = LocalCovePalette.current
    Box(
        modifier = Modifier
            .height(29.dp)
            .clip(CircleShape)
            .background(if (selected) pal.primaryBg else pal.surface)
            .then(if (selected) Modifier else Modifier.border(1.dp, pal.border, CircleShape))
            .clickable(onClick = onClick)
            .padding(horizontal = 11.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(
            text = label,
            fontSize = 11.5.sp,
            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
            color = if (selected) pal.primaryText else pal.textSecondary
        )
    }
}

@Composable
private fun BotComposerChip(label: String, onClick: () -> Unit) {
    val pal = LocalCovePalette.current
    Box(
        modifier = Modifier
            .height(26.dp)
            .clip(RoundedCornerShape(8.dp))
            .background(pal.surfaceMuted)
            .clickable(onClick = onClick)
            .padding(horizontal = 8.5.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(label, fontSize = 11.sp, fontWeight = FontWeight.Medium, color = pal.textSecondary, maxLines = 1)
    }
}

@Composable
private fun BotUpkeepRow(title: String, desc: String, checked: Boolean, onToggle: () -> Unit) {
    val pal = LocalCovePalette.current
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(title, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            Text(desc, fontSize = 11.5.sp, color = pal.textMuted)
        }
        Switch(checked = checked, onCheckedChange = { onToggle() })
    }
}

@Composable
private fun SectionTitleText(text: String) {
    val pal = LocalCovePalette.current
    Text(text, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted, modifier = Modifier.padding(horizontal = 4.dp))
}

@Composable
private fun BotInsetEmpty(text: String) {
    val pal = LocalCovePalette.current
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(pal.surfaceMuted)
            .border(1.dp, pal.borderSubtle, RoundedCornerShape(12.dp))
            .padding(12.dp)
    ) {
        Text(text, fontSize = 12.sp, color = pal.textMuted)
    }
}

private fun goalModeLabel(mode: String, l10n: dev.cove.mobile.i18n.CoveL10n): String = when (mode) {
    "passive" -> l10n.t("bots.goalPassive")
    "auto" -> l10n.t("bots.goalAuto")
    else -> l10n.t("bots.goalSuggest")
}
