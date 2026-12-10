package dev.cove.mobile.ui.screens

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.model.ToolCallRecord
import dev.cove.mobile.ui.components.CoveMarkdownView
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette

@Composable
internal fun ChatActivity(
    turnId: String,
    tools: List<ToolCallRecord>,
    expandedTools: MutableMap<Triple<String, String?, String>, Boolean>,
    activityId: String? = null,
    expanded: Boolean = true,
    onExpandedChange: ((Boolean) -> Unit)? = null
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val shape = RoundedCornerShape(15.dp)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(pal.surface)
            .border(1.dp, pal.border, shape)
    ) {
        if (onExpandedChange != null) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .toggleable(value = expanded, role = Role.Button, onValueChange = onExpandedChange)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                Text(
                    text = l10n.t("detail.activity"),
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Medium,
                    color = pal.text,
                    modifier = Modifier.weight(1f)
                )
                if (tools.any { it.isRunning }) {
                    CircularProgressIndicator(modifier = Modifier.size(12.dp), strokeWidth = 1.5.dp, color = pal.textMuted)
                }
                Text(tools.size.toString(), fontSize = 11.sp, fontFamily = FontFamily.Monospace, color = pal.textMuted)
                Icon(
                    if (expanded) Icons.Rounded.ExpandMore else Icons.Rounded.ChevronRight,
                    null, tint = pal.textMuted, modifier = Modifier.size(16.dp)
                )
            }
        }
        AnimatedVisibility(visible = expanded) {
            Column {
                if (onExpandedChange != null) HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)
                tools.forEachIndexed { index, tool ->
                    key(tool.id) {
                        val toolKey = Triple(turnId, activityId, tool.id)
                        when (tool.kind) {
                            ToolCallRecord.Kind.REASONING -> ReasoningRow(tool.output.ifBlank { tool.label })
                            else -> {
                                val open = expandedTools[toolKey] == true
                                ToolRow(tool, open) { expandedTools[toolKey] = !open }
                            }
                        }
                        if (index < tools.lastIndex) HorizontalDivider(thickness = 1.dp, color = pal.borderSubtle)
                    }
                }
            }
        }
    }
}

@Composable
private fun ReasoningRow(summary: String) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current

    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 9.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp)
    ) {
        Text(l10n.t("detail.reasoning"), fontSize = 12.sp, fontWeight = FontWeight.Medium, color = pal.textSecondary)
        if (summary.isNotBlank()) CoveMarkdownView(summary, baseFontSize = 12.sp, compact = true)
    }
}

@Composable
private fun ToolRow(tool: ToolCallRecord, expanded: Boolean, onToggle: () -> Unit) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val isStatus = tool.kind == ToolCallRecord.Kind.STATUS
    val hasDisclosure = !isStatus || (tool.output.isNotBlank() && tool.output != tool.label)
    val title = if (isStatus) tool.label.ifBlank { tool.output.lineSequence().first() } else tool.label

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .then(if (hasDisclosure) Modifier.clickable(onClick = onToggle) else Modifier)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        if (tool.isRunning) {
            CircularProgressIndicator(modifier = Modifier.size(12.dp), strokeWidth = 1.5.dp, color = pal.textMuted)
        } else {
            val icon = when (tool.kind) {
                ToolCallRecord.Kind.READ -> Icons.Rounded.Description
                ToolCallRecord.Kind.EDIT -> Icons.Rounded.Edit
                ToolCallRecord.Kind.STATUS -> Icons.Rounded.Info
                else -> Icons.Rounded.Terminal
            }
            Icon(icon, null, tint = pal.textSecondary, modifier = Modifier.size(14.dp))
        }
        Text(
            text = title,
            fontSize = 11.5.sp,
            fontWeight = FontWeight.Medium,
            fontFamily = if (isStatus) FontFamily.Default else FontFamily.Monospace,
            color = if (isStatus) pal.textSecondary else pal.text,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f)
        )
        if (!isStatus) {
            val (label, color) = when {
                tool.isRunning -> l10n.t("detail.toolRunning") to pal.textMuted
                tool.failed -> l10n.t("detail.toolFailed") to pal.danger
                else -> "${tool.durationText} ✓" to pal.success
            }
            Text(label, fontSize = 11.sp, fontFamily = FontFamily.Monospace, color = color)
        }
        if (hasDisclosure) {
            Icon(
                if (expanded) Icons.Rounded.ExpandMore else Icons.Rounded.ChevronRight,
                null, tint = pal.textMuted, modifier = Modifier.size(15.dp)
            )
        }
    }
    AnimatedVisibility(visible = hasDisclosure && expanded && tool.output.isNotBlank()) {
        Text(
            text = tool.output,
            fontSize = 11.sp,
            fontFamily = FontFamily.Monospace,
            color = pal.textSecondary,
            modifier = Modifier
                .fillMaxWidth()
                .background(pal.codeBg)
                .padding(horizontal = 12.dp, vertical = 9.dp)
        )
    }
}
