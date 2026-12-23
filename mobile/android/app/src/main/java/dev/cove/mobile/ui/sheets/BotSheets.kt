package dev.cove.mobile.ui.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.model.*
import dev.cove.mobile.store.*
import dev.cove.mobile.ui.components.*
import dev.cove.mobile.ui.screens.BotLaneChip
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette

/** Monochrome Switch colors aligned with DESIGN.md (zero Material3 purple accents). */
@Composable
internal fun coveSwitchColors(): SwitchColors {
    val pal = LocalCovePalette.current
    return SwitchDefaults.colors(
        checkedThumbColor = pal.primaryText,
        checkedTrackColor = pal.primaryBg,
        uncheckedThumbColor = pal.surface,
        uncheckedTrackColor = pal.borderStrong,
        uncheckedBorderColor = Color.Transparent
    )
}

/** Monochrome single-line or multi-line input surface matching Cove DESIGN.md. */
@Composable
internal fun CoveTextField(
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    label: String? = null,
    placeholder: String = "",
    singleLine: Boolean = true,
    minHeight: Dp = 44.dp,
    monospace: Boolean = false
) {
    val pal = LocalCovePalette.current
    val shape = RoundedCornerShape(11.dp)
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(5.dp)) {
        if (!label.isNullOrEmpty()) {
            Text(label, fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = minHeight)
                .clip(shape)
                .background(if (monospace && !singleLine) pal.codeBg else pal.surface)
                .border(1.dp, pal.border, shape)
                .padding(horizontal = 12.dp, vertical = 11.dp),
            contentAlignment = if (singleLine) Alignment.CenterStart else Alignment.TopStart
        ) {
            if (value.isEmpty() && placeholder.isNotEmpty()) {
                Text(
                    text = placeholder,
                    fontSize = if (monospace) 13.sp else 14.sp,
                    fontFamily = if (monospace) FontFamily.Monospace else FontFamily.Default,
                    color = pal.textMuted
                )
            }
            BasicTextField(
                value = value,
                onValueChange = onValueChange,
                singleLine = singleLine,
                textStyle = TextStyle(
                    fontSize = if (monospace) 13.sp else 14.sp,
                    fontFamily = if (monospace) FontFamily.Monospace else FontFamily.Default,
                    color = pal.text
                ),
                cursorBrush = SolidColor(pal.text),
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

/** Monochrome secondary button matching Cove DESIGN.md. */
@Composable
internal fun CoveSecondaryButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    textColor: Color? = null,
    height: Dp = 38.dp
) {
    val pal = LocalCovePalette.current
    val shape = RoundedCornerShape(10.dp)
    Box(
        modifier = modifier
            .height(height)
            .clip(shape)
            .background(pal.surface)
            .border(1.dp, pal.border, shape)
            .clickable(onClick = onClick)
            .padding(horizontal = 12.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(
            text = text,
            fontSize = 12.5.sp,
            fontWeight = FontWeight.SemiBold,
            color = textColor ?: pal.text,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis
        )
    }
}

private val SheetTopShape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp)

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
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 24.dp),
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
            .background(pal.stage)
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

    val providers = remember(state.enabledAgents) {
        state.enabledAgents.map { it.provider }.ifEmpty {
            listOf(AgentProvider.CLAUDE, AgentProvider.CODEX, AgentProvider.ANTIGRAVITY)
        }
    }

    var selectedTemplate by remember { mutableStateOf("custom") }
    var mascotId by remember { mutableStateOf("otter") }
    var bgHex by remember { mutableStateOf("#FEF3C7") }
    var name by remember { mutableStateOf("") }
    var purpose by remember { mutableStateOf("") }
    var provider by remember { mutableStateOf(providers.first()) }
    var selectedRepos by remember { mutableStateOf(state.availableBotRepos.take(1).toSet()) }
    var isSubmitting by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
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
                                .background(if (selected) pal.surfaceMuted else pal.stage)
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
                                .border(if (selected) 2.dp else 0.dp, if (selected) pal.text else Color.Transparent, RoundedCornerShape(13.dp))
                                .clickable { mascotId = mId }
                                .padding(3.dp)
                        ) {
                            BotMascotAvatar(BotAvatarSpec.encodeMascot(mId, bgHex), size = 40.dp)
                        }
                    }
                }
            }

            CoveTextField(
                value = name,
                onValueChange = { name = it },
                label = l10n.t("bots.nameLabel"),
                placeholder = l10n.t("bots.namePlaceholder")
            )
            CoveTextField(
                value = purpose,
                onValueChange = { purpose = it },
                label = l10n.t("bots.purposeLabel"),
                placeholder = l10n.t("bots.purposePlaceholder")
            )

            // Horizontal pill selector avoids squeezing long provider names into a 4-way segmented bar.
            Text(l10n.t("bots.providerLabel"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
            Row(
                modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                providers.forEach { choice ->
                    BotLaneChip(choice.displayName, provider == choice) { provider = choice }
                }
            }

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
                enabled = name.isNotBlank() && !isSubmitting,
                onClick = {
                    if (isSubmitting) return@CovePrimaryButton
                    isSubmitting = true
                    val draft = BotCreateDraft(
                        name = name,
                        purpose = purpose,
                        avatar = BotAvatarSpec.encodeMascot(mascotId, bgHex),
                        templateId = if (selectedTemplate == "custom") "" else selectedTemplate,
                        provider = provider,
                        allowedRepos = selectedRepos.toList()
                    )
                    store.launchAction {
                        try {
                            store.createBot(draft)
                        } finally {
                            isSubmitting = false
                        }
                    }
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

    var name by remember { mutableStateOf("") }
    var selectedIds by remember { mutableStateOf(state.bots.take(2).map { it.id }) }
    var coordinatorMode by remember { mutableStateOf(false) }
    var isSubmitting by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.newGroup"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(
                value = name,
                onValueChange = { name = it },
                label = l10n.t("bots.groupNameLabel"),
                placeholder = l10n.t("bots.groupNamePlaceholder")
            )

            Text(l10n.t("bots.selectMembersLabel"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
            val cardShape = RoundedCornerShape(15.dp)
            Column(
                modifier = Modifier.fillMaxWidth().clip(cardShape).background(pal.stage).border(1.dp, pal.border, cardShape)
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
                    .background(pal.stage)
                    .border(1.dp, pal.border, RoundedCornerShape(14.dp))
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(l10n.t("bots.groupCoordinatorToggle"), fontSize = 13.5.sp, color = pal.text, modifier = Modifier.weight(1f))
                Switch(checked = coordinatorMode, onCheckedChange = { coordinatorMode = it }, colors = coveSwitchColors())
            }

            CovePrimaryButton(
                text = l10n.t("bots.createGroupSubmit"),
                enabled = name.isNotBlank() && selectedIds.size >= 2 && !isSubmitting,
                onClick = {
                    if (isSubmitting) return@CovePrimaryButton
                    isSubmitting = true
                    val groupName = name
                    val members = selectedIds
                    val mode = if (coordinatorMode) (members.firstOrNull() ?: "mention") else "mention"
                    store.launchAction {
                        try {
                            store.createBotGroup(groupName, members, mode)
                        } finally {
                            isSubmitting = false
                        }
                    }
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
    val repos = bot.allowedRepos.ifEmpty { state.availableBotRepos }
    var selectedRepo by remember { mutableStateOf(repos.firstOrNull().orEmpty()) }
    var prompt by remember { mutableStateOf("") }
    var submitted by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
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
            CoveTextField(
                value = prompt,
                onValueChange = { prompt = it },
                placeholder = l10n.t("bots.workerComposerPlaceholder"),
                singleLine = false,
                minHeight = 104.dp
            )
            CovePrimaryButton(
                text = l10n.t("bots.dispatchWorkerSubmit"),
                enabled = prompt.isNotBlank() && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val p = prompt
                    val r = selectedRepo
                    store.launchAction { store.dispatchBotWorker(bot.id, chatId, r, p) }
                    onDismiss()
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
    var objective by remember { mutableStateOf("") }
    var submitted by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.newGoal"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(
                value = objective,
                onValueChange = { objective = it },
                placeholder = l10n.t("bots.goalPlaceholder"),
                singleLine = false,
                minHeight = 104.dp
            )
            CovePrimaryButton(
                text = l10n.t("bots.addGoalSubmit"),
                enabled = objective.isNotBlank() && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val obj = objective
                    val toastTitle = l10n.t("bots.toastGoalCreated")
                    store.launchAction {
                        store.changeBotGoal(bot.id, BotGoalChange(action = "create", objective = obj), toastTitle)
                    }
                    onDismiss()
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
    var fact by remember { mutableStateOf("") }
    var submitted by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.addMemory"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(
                value = fact,
                onValueChange = { fact = it },
                placeholder = l10n.t("bots.memoryPlaceholder"),
                singleLine = false,
                minHeight = 104.dp
            )
            CovePrimaryButton(
                text = l10n.t("bots.addMemorySubmit"),
                enabled = fact.isNotBlank() && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val f = fact
                    store.launchAction { store.addBotMemory(bot.id, f) }
                    onDismiss()
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun EditBotMemorySheet(store: CoveStore, bot: BotModel, entry: BotMemoryEntry, onDismiss: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    var fact by remember(entry.id) { mutableStateOf(entry.fact) }
    var submitted by remember(entry.id) { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.editMemory"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(
                value = fact,
                onValueChange = { fact = it },
                placeholder = l10n.t("bots.memoryPlaceholder"),
                singleLine = false,
                minHeight = 104.dp
            )
            CovePrimaryButton(
                text = l10n.t("bots.saveToHost"),
                enabled = fact.isNotBlank() && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val f = fact
                    store.launchAction { store.updateBotMemory(bot.id, entry.id, f) }
                    onDismiss()
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NewBotAutomationSheet(store: CoveStore, bot: BotModel, onDismiss: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    var title by remember { mutableStateOf("") }
    var schedule by remember { mutableStateOf("0 9 * * 1-5") }
    var prompt by remember { mutableStateOf("") }
    var silentWhenOK by remember { mutableStateOf(true) }
    var submitted by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.newAutomation"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(value = title, onValueChange = { title = it }, placeholder = l10n.t("bots.autoTitlePlaceholder"))
            CoveTextField(value = schedule, onValueChange = { schedule = it }, placeholder = l10n.t("bots.autoSchedulePlaceholder"), monospace = true)
            CoveTextField(
                value = prompt,
                onValueChange = { prompt = it },
                placeholder = l10n.t("bots.autoPromptPlaceholder"),
                singleLine = false,
                minHeight = 90.dp
            )
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(12.dp))
                    .background(pal.stage)
                    .border(1.dp, pal.border, RoundedCornerShape(12.dp))
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(l10n.t("bots.silentWhenOKTitle"), fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
                    Text(l10n.t("bots.silentWhenOKDesc"), fontSize = 11.5.sp, color = pal.textMuted)
                }
                Switch(checked = silentWhenOK, onCheckedChange = { silentWhenOK = it }, colors = coveSwitchColors())
            }
            CovePrimaryButton(
                text = l10n.t("bots.createSubmit"),
                enabled = title.isNotBlank() && prompt.isNotBlank() && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val draft = BotAutomationDraft(
                        title = title,
                        prompt = prompt,
                        trigger = "Schedule",
                        schedule = schedule,
                        cronExpr = schedule,
                        silentWhenOK = silentWhenOK
                    )
                    store.launchAction { store.addBotAutomation(bot.id, draft) }
                    onDismiss()
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddBotAllowedUserSheet(store: CoveStore, bot: BotModel, onDismiss: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    var name by remember { mutableStateOf("") }
    var userId by remember { mutableStateOf("") }
    var channel by remember { mutableStateOf("") }
    var submitted by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = SheetTopShape
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(l10n.t("bots.addCallerTitle"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = pal.text)
            CoveTextField(value = name, onValueChange = { name = it }, placeholder = l10n.t("bots.callerNamePlaceholder"))
            CoveTextField(value = userId, onValueChange = { userId = it }, placeholder = l10n.t("bots.callerIDPlaceholder"), monospace = true)
            Row(
                modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                listOf("", "telegram", "feishu", "slack", "discord").forEach { ch ->
                    val label = if (ch.isEmpty()) l10n.t("bots.allChannels") else ch.replaceFirstChar { it.uppercase() }
                    BotLaneChip(label, channel == ch) { channel = ch }
                }
            }
            CovePrimaryButton(
                text = l10n.t("bots.addCallerSubmit"),
                enabled = (name.isNotBlank() || userId.isNotBlank()) && !submitted,
                onClick = {
                    if (submitted) return@CovePrimaryButton
                    submitted = true
                    val n = name
                    val uid = userId
                    val ch = channel
                    store.launchAction { store.addBotAllowedUser(bot.id, n, uid, ch) }
                    onDismiss()
                },
                modifier = Modifier.fillMaxWidth()
            )
        }
    }
}
