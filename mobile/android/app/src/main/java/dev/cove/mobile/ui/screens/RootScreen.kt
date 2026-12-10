package dev.cove.mobile.ui.screens

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.model.RootTab
import dev.cove.mobile.store.CoveStore
import dev.cove.mobile.store.CoveUiState
import dev.cove.mobile.ui.components.CoveToastOverlay
import dev.cove.mobile.ui.sheets.CommitPushSheet
import dev.cove.mobile.ui.sheets.CreatePRSheet
import dev.cove.mobile.ui.sheets.NewTaskSheet
import dev.cove.mobile.ui.sheets.QRPairingSheet
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette

@Composable
fun RootScreen(store: CoveStore) {
    val state by store.state.collectAsState()
    val pal = LocalCovePalette.current

    Box(modifier = Modifier.fillMaxSize().background(pal.stage)) {
        AnimatedContent(
            targetState = state.activeThreadId,
            transitionSpec = {
                if (targetState != null) {
                    (slideInHorizontally(tween(240)) { it / 3 } + fadeIn(tween(200)))
                        .togetherWith(slideOutHorizontally(tween(240)) { -it / 5 } + fadeOut(tween(180)))
                } else {
                    (slideInHorizontally(tween(240)) { -it / 5 } + fadeIn(tween(200)))
                        .togetherWith(slideOutHorizontally(tween(240)) { it / 3 } + fadeOut(tween(180)))
                }
            },
            label = "rootNav"
        ) { openThreadId ->
            if (openThreadId != null) {
                ThreadDetailScreen(store = store, state = state, threadId = openThreadId)
            } else {
                Box(modifier = Modifier.fillMaxSize()) {
                    when (state.activeTab) {
                        RootTab.INBOX -> InboxScreen(store = store, state = state)
                        RootTab.PROJECTS -> ProjectsScreen(store = store, state = state)
                        RootTab.HOST -> HostSettingsScreen(store = store, state = state)
                    }

                    // Floating pill TabBar + "+" FAB matching iOS RootTabView
                    FloatingBottomDock(
                        store = store,
                        state = state,
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .navigationBarsPadding()
                            .padding(horizontal = 16.dp, vertical = 12.dp)
                    )
                }
            }
        }

        // Top floating Toast overlay
        Box(
            modifier = Modifier
                .align(Alignment.TopCenter)
                .statusBarsPadding()
                .padding(top = 6.dp)
        ) {
            CoveToastOverlay(toast = state.toast) { tid ->
                store.openThread(tid)
            }
        }
    }

    // Modal Bottom Sheets
    if (state.showQRPairingSheet) {
        QRPairingSheet(store = store, state = state) {
            store.setShowQRPairingSheet(false)
        }
    }
    if (state.showNewTaskSheet) {
        NewTaskSheet(store = store, state = state) {
            store.setShowNewTaskSheet(false)
        }
    }
    state.commitSheetThreadId?.let { tid ->
        CommitPushSheet(store = store, state = state, threadId = tid) {
            store.setCommitSheetThread(null)
        }
    }
    state.prSheetThreadId?.let { tid ->
        CreatePRSheet(store = store, state = state, threadId = tid) {
            store.setPRSheetThread(null)
        }
    }
}

@Composable
private fun FloatingBottomDock(
    store: CoveStore,
    state: CoveUiState,
    modifier: Modifier = Modifier
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current

    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        // 3-tab floating pill bar
        Row(
            modifier = Modifier
                .weight(1f)
                .height(60.dp)
                .shadow(14.dp, CircleShape)
                .clip(CircleShape)
                .background(pal.surface.copy(alpha = 0.96f))
                .border(1.dp, pal.border, CircleShape)
                .padding(horizontal = 6.dp, vertical = 5.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            RootTab.entries.forEach { tab ->
                val selected = state.activeTab == tab
                val icon = when (tab) {
                    RootTab.INBOX -> Icons.Rounded.Inbox
                    RootTab.PROJECTS -> Icons.Rounded.Folder
                    RootTab.HOST -> Icons.Rounded.Computer
                }
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxHeight()
                        .clip(CircleShape)
                        .background(if (selected) pal.surfaceMuted else Color.Transparent)
                        .clickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null
                        ) { store.setActiveTab(tab) },
                    contentAlignment = Alignment.Center
                ) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(2.dp)
                    ) {
                        Box {
                            Icon(
                                imageVector = icon,
                                contentDescription = l10n.t(tab.i18nKey),
                                tint = if (selected) pal.text else pal.textMuted,
                                modifier = Modifier.size(20.dp)
                            )
                            if (tab == RootTab.INBOX && state.pendingApprovals.isNotEmpty()) {
                                Box(
                                    modifier = Modifier
                                        .align(Alignment.TopEnd)
                                        .offset(x = 4.dp, y = (-2).dp)
                                        .size(8.dp)
                                        .clip(CircleShape)
                                        .background(pal.warning)
                                )
                            }
                        }
                        Text(
                            text = l10n.t(tab.i18nKey),
                            fontSize = 10.sp,
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                            color = if (selected) pal.text else pal.textMuted,
                            maxLines = 1
                        )
                    }
                }
            }
        }

        // Circular "+" quick-dispatch FAB
        Box(
            modifier = Modifier
                .size(58.dp)
                .shadow(14.dp, CircleShape)
                .clip(CircleShape)
                .background(pal.primaryBg)
                .clickable {
                    if (state.isLiveMode) store.setShowNewTaskSheet(true)
                    else store.setShowQRPairingSheet(true)
                },
            contentAlignment = Alignment.Center
        ) {
            Icon(
                imageVector = Icons.Rounded.Add,
                contentDescription = l10n.t("newTask.title"),
                tint = pal.primaryText,
                modifier = Modifier.size(26.dp)
            )
        }
    }
}
