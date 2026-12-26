package dev.cove.mobile.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.data.HostSummary
import dev.cove.mobile.model.HostConnectionState
import dev.cove.mobile.store.CoveStore
import dev.cove.mobile.store.CoveUiState
import dev.cove.mobile.ui.components.CovePrimaryButton
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette
import kotlinx.coroutines.launch

@Composable
internal fun WorkspaceTitle(title: String, openHosts: () -> Unit) {
    val pal = LocalCovePalette.current
    IconButton(onClick = openHosts, modifier = Modifier.size(40.dp)) {
        Icon(Icons.Rounded.Menu, LocalCoveL10n.current.t("host.saved"), tint = pal.text)
    }
    Text(
        text = title, fontSize = 28.sp, fontWeight = FontWeight.Bold,
        letterSpacing = (-0.6).sp, color = pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis
    )
}

@Composable
internal fun HostSidebar(store: CoveStore, state: CoveUiState, content: @Composable (openHosts: () -> Unit) -> Unit) {
    val drawer = rememberDrawerState(DrawerValue.Closed)
    val scope = rememberCoroutineScope()
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val close: () -> Unit = { scope.launch { drawer.close() } }

    ModalNavigationDrawer(
        drawerState = drawer,
        drawerContent = {
            ModalDrawerSheet(
                drawerState = drawer,
                modifier = Modifier.widthIn(max = 360.dp).fillMaxWidth(0.86f),
                drawerContainerColor = pal.surface,
                drawerContentColor = pal.text
            ) {
                Column(Modifier.fillMaxSize().padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            l10n.t("host.saved"), modifier = Modifier.weight(1f).padding(start = 12.dp),
                            fontSize = 22.sp, fontWeight = FontWeight.Bold
                        )
                        IconButton(onClick = close) { Icon(Icons.Rounded.Close, l10n.t("common.close")) }
                    }
                    LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        if (state.savedHosts.isEmpty()) {
                            item { Text(l10n.t("host.unpairedTitle"), color = pal.textMuted, modifier = Modifier.padding(14.dp)) }
                        }
                        items(state.savedHosts, key = { it.id }) { host ->
                            val selected = host.id == state.savedHosts.first().id
                            SavedHostRow(store, host, selected) {
                                if (selected) close() else store.selectHost(host.id)
                            }
                        }
                    }
                    if (state.isLiveMode && state.connectionState != HostConnectionState.LIVE) {
                        TextButton(onClick = {
                            close()
                            store.launchAction { store.reconnectNow() }
                        }, modifier = Modifier.fillMaxWidth()) {
                            Text(l10n.t("host.reconnectNow"), color = pal.text)
                        }
                    }
                    CovePrimaryButton(l10n.t("host.add"), modifier = Modifier.fillMaxWidth(), icon = Icons.Rounded.Add) {
                        close()
                        store.setShowQRPairingSheet(true)
                    }
                }
            }
        }
    ) {
        content { scope.launch { drawer.open() } }
    }
}

@Composable
private fun SavedHostRow(store: CoveStore, host: HostSummary, selected: Boolean, onSelect: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    var expanded by remember { mutableStateOf(false) }
    var editing by remember { mutableStateOf(false) }
    var removing by remember { mutableStateOf(false) }
    var alias by remember(host.name) { mutableStateOf(host.name) }
    Row(
        Modifier.fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(if (selected) pal.surfaceMuted else pal.surface)
            .selectable(selected = selected, onClick = onSelect)
            .padding(start = 14.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Icon(
            if (selected) Icons.Rounded.CheckCircle else Icons.Rounded.DesktopWindows,
            contentDescription = null, modifier = Modifier.size(20.dp), tint = pal.textSecondary
        )
        Column(Modifier.weight(1f)) {
            Text(host.name, color = pal.text, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(host.address, color = pal.textMuted, fontSize = 11.sp, fontFamily = FontFamily.Monospace,
                maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        }
        Box {
            IconButton(onClick = { expanded = true }) {
                Icon(Icons.Rounded.MoreHoriz, host.name, tint = pal.textSecondary)
            }
            DropdownMenu(expanded, onDismissRequest = { expanded = false }) {
                DropdownMenuItem(text = { Text(l10n.t("host.rename")) }, onClick = {
                    expanded = false
                    alias = host.name
                    editing = true
                })
                DropdownMenuItem(text = { Text(l10n.t("host.remove"), color = pal.danger) }, onClick = {
                    expanded = false
                    removing = true
                })
            }
        }
    }
    if (editing || removing) {
        val dismiss = { editing = false; removing = false }
        AlertDialog(
            onDismissRequest = dismiss,
            title = { Text(if (editing) l10n.t("host.rename") else l10n.tf("host.removeConfirm", mapOf("name" to host.name))) },
            text = {
                if (editing) OutlinedTextField(alias, { alias = it }, singleLine = true)
                else Text(host.address)
            },
            confirmButton = {
                TextButton(onClick = {
                    if (editing) store.renameHost(host.id, alias) else store.removeHost(host.id)
                    dismiss()
                }) { Text(l10n.t(if (editing) "common.ok" else "host.remove")) }
            },
            dismissButton = { TextButton(onClick = dismiss) { Text(l10n.t("common.cancel")) } }
        )
    }
}
