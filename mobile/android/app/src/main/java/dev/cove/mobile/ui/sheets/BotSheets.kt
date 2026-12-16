package dev.cove.mobile.ui.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.model.*
import dev.cove.mobile.store.*
import dev.cove.mobile.ui.components.*
import dev.cove.mobile.ui.screens.BotLaneChip
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun QuickCreateActionSheet(
    store: CoveStore,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.stage
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 18.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(l10n.t("bots.quickCreateTitle"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            QuickActionTile(Icons.Rounded.SmartToy, l10n.t("bots.newBot"), l10n.t("bots.newBotDesc")) {
                onDismiss()
                store.setShowCreateBotSheet(true)
            }
            QuickActionTile(Icons.Rounded.Groups, l10n.t("bots.newGroup"), l10n.t("bots.newGroupDesc")) {
                onDismiss()
                store.setShowCreateGroupSheet(true)
            }
            QuickActionTile(Icons.Rounded.AddComment, l10n.t("tab.quickTask"), l10n.t("bots.quickTaskDesc")) {
                onDismiss()
                store.setShowNewTaskSheet(true)
            }
        }
    }
}

@Composable
private fun QuickActionTile(icon: ImageVector, title: String, subtitle: String, onClick: () -> Unit) {
    val pal = LocalCovePalette.current
    val shape = RoundedCornerShape(15.dp)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(pal.surface)
            .border(1.dp, pal.border, shape)
            .clickable(onClick = onClick)
            .padding(13.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        Box(
            modifier = Modifier.size(40.dp).clip(RoundedCornerShape(11.dp)).background(pal.surfaceMuted),
            contentAlignment = Alignment.Center
        ) {
            Icon(icon, null, tint = pal.text, modifier = Modifier.size(20.dp))
        }
        Column(modifier = Modifier.weight(1f)) {
            Text(title, fontSize = 14.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            Text(subtitle, fontSize = 12.sp, color = pal.textMuted)
        }
        Icon(Icons.Rounded.ChevronRight, null, tint = pal.textMuted, modifier = Modifier.size(18.dp))
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun CreateBotSheet(
    store: CoveStore,
    state: CoveUiState,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()

    var selectedTemplate by remember { mutableStateOf("custom") }
    var mascotId by remember { mutableStateOf("otter") }
    var bgHex by remember { mutableStateOf("#FEF3C7") }
    var name by remember { mutableStateOf("") }
    var purpose by remember { mutableStateOf("") }
    var provider by remember { mutableStateOf(AgentProvider.CLAUDE) }
    var selectedRepos by remember { mutableStateOf(state.availableBotRepos.take(1).toSet()) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.stage
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            Text(l10n.t("bots.newBot"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)

            // Templates 2x2
            Text(l10n.t("bots.templatesLabel"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
            BotTemplatePreset.all.chunked(2).forEach { pair ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    pair.forEach { tpl ->
                        val selected = selectedTemplate == tpl.id
                        val shape = RoundedCornerShape(13.dp)
                        Row(
                            modifier = Modifier
                                .weight(1f)
                                .clip(shape)
                                .background(if (selected) pal.surfaceMuted else pal.surface)
                                .border(1.dp, if (selected) pal.text else pal.border, shape)
                                .clickable {
                                    selectedTemplate = tpl.id
                                    mascotId = tpl.avatar
                                    bgHex = tpl.bgHex
                                    if (tpl.id != "custom") {
                                        name = l10n.t(tpl.titleKey)
                                        purpose = l10n.t(tpl.purposeKey)
                                    }
                                }
                                .padding(10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            BotMascotAvatar(BotAvatarSpec.encodeMascot(tpl.avatar, tpl.bgHex), size = 30.dp)
                            Column(modifier = Modifier.weight(1f)) {
                                Text(l10n.t(tpl.titleKey), fontSize = 12.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                Text(l10n.t(tpl.purposeKey), fontSize = 10.5.sp, color = pal.textMuted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
            }

            // Avatar & Swatches
            Text(l10n.t("bots.avatarLabel"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                BotMascotAvatar(BotAvatarSpec.encodeMascot(mascotId, bgHex), size = 50.dp)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(7.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    BotAvatarSpec.swatches.forEach { hex ->
                        val selected = bgHex.equals(hex, ignoreCase = true)
                        Box(
                            modifier = Modifier
                                .size(24.dp)
                                .clip(CircleShape)
                                .background(parseHexColor(hex))
                                .border(if (selected) 2.5.dp else 1.dp, if (selected) pal.text else pal.borderStrong, CircleShape)
                                .clickable { bgHex = hex }
                        )
                    }
                }
            }

            BotAvatarSpec.mascotIds.chunked(6).forEach { rowIds ->
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    rowIds.forEach { mId ->
                        val selected = mascotId == mId
                        Box(
                            modifier = Modifier
                                .clip(RoundedCornerShape(13.dp))
                                .border(if (selected) 2.dp else 0.dp, if (selected) pal.text else pal.stage, RoundedCornerShape(13.dp))
                                .clickable { mascotId = mId }
                                .padding(3.dp)
                        ) {
                            BotMascotAvatar(BotAvatarSpec.encodeMascot(mId, bgHex), size = 40.dp)
                        }
                    }
                }
            }

            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                label = { Text(l10n.t("bots.nameLabel")) },
                placeholder = { Text(l10n.t("bots.namePlaceholder")) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = purpose,
                onValueChange = { purpose = it },
                label = { Text(l10n.t("bots.purposeLabel")) },
                placeholder = { Text(l10n.t("bots.purposePlaceholder")) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            val providers = state.enabledAgents.take(4).map { it.provider }.ifEmpty { listOf(AgentProvider.CLAUDE, AgentProvider.CODEX, AgentProvider.ANTIGRAVITY) }
            CoveSegmented(
                options = providers,
                selected = provider.takeIf { it in providers } ?: providers.first(),
                onSelect = { provider = it },
                labelOf = { it.displayName }
            )

            if (state.availableBotRepos.isNotEmpty()) {
                Text(l10n.t("bots.allowedReposTitle"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    state.availableBotRepos.forEach { repo ->
                        val on = repo in selectedRepos
                        BotLaneChip("${if (on) "✓" else "+"} $repo", on) {
                            selectedRepos = if (on) selectedRepos - repo else selectedRepos + repo
                        }
                    }
                }
            }

            CovePrimaryButton(
                text = l10n.t("bots.createSubmit"),
                enabled = name.isNotBlank(),
                onClick = {
                    val draft = BotCreateDraft(
                        name = name,
                        purpose = purpose,
                        avatar = BotAvatarSpec.encodeMascot(mascotId, bgHex),
                        templateId = if (selectedTemplate == "custom") "" else selectedTemplate,
                        provider = provider,
                        allowedRepos = selectedRepos.toList()
                    )
                    scope.launch { store.createBot(draft) }
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun CreateBotGroupSheet(
    store: CoveStore,
    state: CoveUiState,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()

    var name by remember { mutableStateOf("") }
    var selectedIds by remember { mutableStateOf(state.bots.take(2).map { it.id }) }
    var coordinatorMode by remember { mutableStateOf(false) }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = pal.stage) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.newGroup"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                label = { Text(l10n.t("bots.groupNameLabel")) },
                placeholder = { Text(l10n.t("bots.groupNamePlaceholder")) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            Text(l10n.t("bots.selectMembersLabel"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
            val cardShape = RoundedCornerShape(15.dp)
            Column(
                modifier = Modifier.fillMaxWidth().clip(cardShape).background(pal.surface).border(1.dp, pal.border, cardShape)
            ) {
                state.bots.forEachIndexed { idx, bot ->
                    val on = bot.id in selectedIds
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { selectedIds = if (on) selectedIds - bot.id else selectedIds + bot.id }
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        BotMascotAvatar(bot.avatar, size = 32.dp)
                        Column(Modifier.weight(1f)) {
                            Text(bot.name, fontSize = 13.5.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                            Text(bot.purpose, fontSize = 11.5.sp, color = pal.textMuted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        Icon(
                            if (on) Icons.Rounded.CheckCircle else Icons.Rounded.RadioButtonUnchecked,
                            null,
                            tint = if (on) pal.primaryBg else pal.borderStrong
                        )
                    }
                    if (idx < state.bots.lastIndex) {
                        HorizontalDivider(Modifier.padding(horizontal = 12.dp), thickness = 1.dp, color = pal.borderSubtle)
                    }
                }
            }

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(14.dp))
                    .background(pal.surface)
                    .border(1.dp, pal.border, RoundedCornerShape(14.dp))
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(l10n.t("bots.groupCoordinatorToggle"), fontSize = 13.5.sp, color = pal.text, modifier = Modifier.weight(1f))
                Switch(checked = coordinatorMode, onCheckedChange = { coordinatorMode = it })
            }

            CovePrimaryButton(
                text = l10n.t("bots.createGroupSubmit"),
                enabled = name.isNotBlank() && selectedIds.size >= 2,
                onClick = {
                    val mode = if (coordinatorMode) (selectedIds.firstOrNull() ?: "mention") else "mention"
                    scope.launch { store.createBotGroup(name, selectedIds, mode) }
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DispatchWorkerSheet(
    store: CoveStore,
    state: CoveUiState,
    bot: BotModel,
    chatId: String,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    val repos = bot.allowedRepos.ifEmpty { state.availableBotRepos }
    var selectedRepo by remember { mutableStateOf(repos.firstOrNull().orEmpty()) }
    var prompt by remember { mutableStateOf("") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = pal.stage) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 18.dp).padding(bottom = 30.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.dispatchWorkerTitle"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            if (repos.isNotEmpty()) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    repos.forEach { repo ->
                        BotLaneChip(repo, selectedRepo == repo) { selectedRepo = repo }
                    }
                }
            }
            OutlinedTextField(
                value = prompt,
                onValueChange = { prompt = it },
                modifier = Modifier.fillMaxWidth().heightIn(min = 100.dp),
                placeholder = { Text(l10n.t("bots.workerComposerPlaceholder")) }
            )
            CovePrimaryButton(
                text = l10n.t("bots.dispatchWorkerSubmit"),
                enabled = prompt.isNotBlank(),
                onClick = {
                    val p = prompt
                    val r = selectedRepo
                    onDismiss()
                    scope.launch { store.dispatchBotWorker(bot.id, chatId, r, p) }
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NewBotGoalSheet(store: CoveStore, bot: BotModel, onDismiss: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    var objective by remember { mutableStateOf("") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = pal.stage) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 18.dp).padding(bottom = 30.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.newGoal"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            OutlinedTextField(
                value = objective,
                onValueChange = { objective = it },
                modifier = Modifier.fillMaxWidth().heightIn(min = 100.dp)
            )
            CovePrimaryButton(
                text = l10n.t("bots.addGoalSubmit"),
                enabled = objective.isNotBlank(),
                onClick = {
                    val obj = objective
                    onDismiss()
                    scope.launch {
                        store.changeBotGoal(bot.id, BotGoalChange(action = "create", objective = obj), l10n.t("bots.toastGoalCreated"))
                    }
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddBotMemorySheet(store: CoveStore, bot: BotModel, onDismiss: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    var fact by remember { mutableStateOf("") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = pal.stage) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 18.dp).padding(bottom = 30.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.addMemory"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            OutlinedTextField(
                value = fact,
                onValueChange = { fact = it },
                modifier = Modifier.fillMaxWidth().heightIn(min = 100.dp)
            )
            CovePrimaryButton(
                text = l10n.t("bots.addMemorySubmit"),
                enabled = fact.isNotBlank(),
                onClick = {
                    val f = fact
                    onDismiss()
                    scope.launch { store.addBotMemory(bot.id, f) }
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}
