package dev.cove.mobile.ui.components

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.R
import dev.cove.mobile.model.BotAvatarSpec
import dev.cove.mobile.model.BotItem
import dev.cove.mobile.model.BotModel
import dev.cove.mobile.model.isBotApprovalDenial
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette

fun parseHexColor(hex: String, fallback: Color = Color(0xFFCCFBF1)): Color {
    val cleaned = hex.trim().removePrefix("#")
    if (cleaned.length != 6) return fallback
    val value = cleaned.toLongOrNull(16) ?: return fallback
    return Color((0xFF000000L or value))
}

@Composable
fun BotMascotAvatar(
    avatarSpec: String,
    size: Dp = 40.dp,
    statusColor: Color? = null,
    paused: Boolean = false,
    modifier: Modifier = Modifier
) {
    val pal = LocalCovePalette.current
    val spec = BotAvatarSpec.parse(avatarSpec)
    val bgColor = parseHexColor(spec.bgHex)
    val corner = RoundedCornerShape((size.value * 0.28f).dp)

    Box(modifier = modifier.size(size)) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .clip(corner)
                .background(bgColor)
                .border(1.dp, pal.borderSubtle, corner)
                .alpha(if (paused) 0.58f else 1f),
            contentAlignment = Alignment.Center
        ) {
            if (spec.isBadge) {
                val fg = if (spec.bgHex.equals("#1E293B", ignoreCase = true)) Color(0xFFF8FAFC) else Color(0xFF0F172A)
                Text(
                    text = spec.badgeText,
                    fontSize = (size.value * if (spec.badgeText.length <= 1) 0.50f else 0.34f).sp,
                    fontWeight = FontWeight.SemiBold,
                    color = fg
                )
            } else {
                Canvas(modifier = Modifier.fillMaxSize(0.92f)) {
                    drawCoveMascot(spec.mascotId)
                }
            }
        }

        if (statusColor != null) {
            val dotSize = maxOf(9f, size.value * 0.25f).dp
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .offset(x = 2.dp, y = 2.dp)
                    .size(dotSize)
                    .clip(CircleShape)
                    .background(statusColor)
                    .border(2.dp, pal.surface, CircleShape)
            )
        }
    }
}

@Composable
fun BotGroupAvatarStack(
    avatars: List<String>,
    size: Dp = 42.dp,
    modifier: Modifier = Modifier
) {
    val pal = LocalCovePalette.current
    val first = avatars.firstOrNull() ?: "whale"
    val second = avatars.getOrNull(1) ?: first
    val tile = (size.value * 0.67f).dp
    val corner = RoundedCornerShape((tile.value * 0.28f).dp)

    Box(modifier = modifier.size(size)) {
        BotMascotAvatar(
            avatarSpec = second,
            size = tile,
            modifier = Modifier
                .align(Alignment.BottomEnd)
                .border(2.dp, pal.surface, corner)
        )
        BotMascotAvatar(
            avatarSpec = first,
            size = tile,
            modifier = Modifier
                .align(Alignment.TopStart)
                .border(2.dp, pal.surface, corner)
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun BotNeedsYouCard(
    bot: BotModel,
    item: BotItem,
    showBotHeader: Boolean = true,
    onTapHeader: (() -> Unit)? = null,
    onResolve: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val kindLabel = if (item.kind == "approval") l10n.t("bots.itemApproval") else l10n.t("bots.itemDecision")
    val choices = item.suggestions.ifEmpty { listOf(l10n.t("approval.allow"), l10n.t("approval.deny")) }
    val shape = RoundedCornerShape(17.dp)

    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(shape)
            .background(pal.surface)
            .border(1.dp, pal.warningBorder, shape)
            .padding(13.dp),
        verticalArrangement = Arrangement.spacedBy(9.dp)
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .clickable(enabled = onTapHeader != null) { onTapHeader?.invoke() },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                if (showBotHeader) {
                    BotMascotAvatar(avatarSpec = bot.avatar, size = 28.dp)
                }
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = if (showBotHeader) bot.name else l10n.tf("bots.itemNumber", mapOf("num" to "${item.num}")),
                        fontSize = 12.5.sp,
                        fontWeight = FontWeight.SemiBold,
                        color = pal.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    if (item.origin.isNotEmpty()) {
                        Text(
                            text = item.origin,
                            fontSize = 10.5.sp,
                            fontFamily = FontFamily.Monospace,
                            color = pal.textMuted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
            }

            Box(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(pal.warningBg)
                    .padding(horizontal = 8.dp, vertical = 3.dp)
            ) {
                Text(
                    text = "#${item.num} · $kindLabel",
                    fontSize = 10.5.sp,
                    fontWeight = FontWeight.SemiBold,
                    color = pal.warning
                )
            }
        }

        Text(
            text = item.title,
            fontSize = 13.5.sp,
            fontWeight = FontWeight.SemiBold,
            color = pal.text,
            lineHeight = 19.sp
        )

        if (item.detail.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(10.dp))
                    .background(pal.surfaceMuted)
                    .border(1.dp, pal.borderSubtle, RoundedCornerShape(10.dp))
                    .padding(horizontal = 10.dp, vertical = 8.dp)
            ) {
                Text(
                    text = item.detail,
                    fontSize = 12.sp,
                    color = pal.textSecondary,
                    lineHeight = 17.sp
                )
            }
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(7.dp),
            verticalArrangement = Arrangement.spacedBy(7.dp)
        ) {
            choices.forEachIndexed { idx, choice ->
                val isDenial = isBotApprovalDenial(choice, choices)
                val isPrimary = idx == 0 && !isDenial
                val btnShape = RoundedCornerShape(9.dp)
                Box(
                    modifier = Modifier
                        .clip(btnShape)
                        .background(if (isPrimary) pal.primaryBg else pal.surface)
                        .then(if (isPrimary) Modifier else Modifier.border(1.dp, pal.border, btnShape))
                        .clickable { onResolve(choice) }
                        .padding(horizontal = 12.dp, vertical = 7.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        text = choice,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.SemiBold,
                        color = when {
                            isPrimary -> pal.primaryText
                            isDenial -> pal.danger
                            else -> pal.text
                        }
                    )
                }
            }
        }
    }
}

private fun DrawScope.drawCoveMascot(mascotId: String) {
    val s = minOf(size.width, size.height) / 64f
    fun pt(x: Float, y: Float) = Offset(x * s, y * s)

    fun bustPath(topY: Float, leftX: Float = 12f, rightX: Float = 52f, shoulderY: Float = 56f): Path = Path().apply {
        moveTo(leftX * s, shoulderY * s)
        cubicTo(leftX * s, (topY + (shoulderY - topY) * 0.36f) * s, (leftX + 8f) * s, topY * s, 32f * s, topY * s)
        cubicTo((rightX - 8f) * s, topY * s, rightX * s, (topY + (shoulderY - topY) * 0.36f) * s, rightX * s, shoulderY * s)
        lineTo(rightX * s, 64f * s)
        lineTo(leftX * s, 64f * s)
        close()
    }

    fun drawEyes(cy: Float = 35.5f, dx: Float = 7.5f, r: Float = 3f) {
        drawCircle(Color(0xFF0F172A), r * s, pt(32f - dx, cy))
        drawCircle(Color(0xFF0F172A), r * s, pt(32f + dx, cy))
        drawCircle(Color.White, 1.05f * s, pt(32f - dx - 1f, cy - 1f))
        drawCircle(Color.White, 1.05f * s, pt(32f + dx - 1f, cy - 1f))
    }

    fun drawCheeks(cy: Float = 41.5f, dx: Float = 13.5f, alpha: Float = 0.40f) {
        val c = Color(0xFFFB7185).copy(alpha = alpha)
        drawOval(c, topLeft = pt(32f - dx - 3.2f, cy - 1.8f), size = Size(6.4f * s, 3.6f * s))
        drawOval(c, topLeft = pt(32f + dx - 3.2f, cy - 1.8f), size = Size(6.4f * s, 3.6f * s))
    }

    fun drawSmile(y: Float, depth: Float, color: Color) {
        val p = Path().apply {
            moveTo(28.8f * s, y * s)
            quadraticTo(32f * s, (y + depth) * s, 35.2f * s, y * s)
        }
        drawPath(p, color, style = Stroke(width = 2.1f * s, cap = StrokeCap.Round))
    }

    when (mascotId) {
        "whale" -> {
            drawLine(Color(0xFF0EA5E9), pt(32f, 16f), pt(32f, 10f), strokeWidth = 2.2f * s, cap = StrokeCap.Round)
            drawPath(bustPath(16f, 11f, 53f, 54f), Color(0xFF0F766E))
            drawPath(bustPath(37f, 18f, 46f, 53f), Color(0xFFF0FDFA))
            drawCheeks(41.5f, 14f, 0.38f)
            drawEyes(36f)
            drawSmile(43f, 3.5f, Color(0xFF0F766E))
        }
        "owl" -> {
            drawPath(Path().apply { moveTo(16f * s, 14f * s); lineTo(23f * s, 22f * s); lineTo(14f * s, 22f * s); close() }, Color(0xFF4338CA))
            drawPath(Path().apply { moveTo(48f * s, 14f * s); lineTo(41f * s, 22f * s); lineTo(50f * s, 22f * s); close() }, Color(0xFF4338CA))
            drawPath(bustPath(16f), Color(0xFF4F46E5))
            drawPath(bustPath(39f, 20f, 44f, 52f), Color(0xFFE0E7FF))
            drawCircle(Color.White, 7.5f * s, pt(24.5f, 34.5f))
            drawCircle(Color.White, 7.5f * s, pt(39.5f, 34.5f))
            drawEyes(34.5f, 7.5f, 3.2f)
            drawPath(Path().apply { moveTo(29f * s, 40.5f * s); lineTo(32f * s, 45f * s); lineTo(35f * s, 40.5f * s); close() }, Color(0xFFF59E0B))
        }
        "crab" -> {
            drawCircle(Color(0xFFEA580C), 6.5f * s, pt(16f, 21f))
            drawCircle(Color(0xFFEA580C), 6.5f * s, pt(48f, 21f))
            drawPath(bustPath(20f, 11f, 53f, 56f), Color(0xFFF97316))
            drawPath(bustPath(41f, 20f, 44f, 54f), Color(0xFFFED7AA))
            drawCheeks(41.5f, 13.5f, 0.45f)
            drawEyes(36f)
            drawSmile(42.5f, 3.5f, Color(0xFF7C2D12))
        }
        "penguin" -> {
            drawPath(bustPath(15f), Color(0xFF1E293B))
            drawPath(bustPath(27f, 18f, 46f, 52f), Color(0xFFFFFBEB))
            drawCheeks(41.5f, 13.5f, 0.38f)
            drawEyes(36f)
            drawPath(Path().apply { moveTo(28.5f * s, 40.5f * s); quadraticTo(32f * s, 46f * s, 35.5f * s, 40.5f * s); close() }, Color(0xFFF59E0B))
        }
        "otter" -> {
            drawCircle(Color(0xFF92400E), 6f * s, pt(16.5f, 23.5f))
            drawCircle(Color(0xFF92400E), 6f * s, pt(47.5f, 23.5f))
            drawCircle(Color(0xFFD97706), 3f * s, pt(16.5f, 23.5f))
            drawCircle(Color(0xFFD97706), 3f * s, pt(47.5f, 23.5f))
            drawPath(bustPath(16f), Color(0xFFB45309))
            drawOval(Color(0xFFFEF3C7), topLeft = pt(18f, 32f), size = Size(28f * s, 22f * s))
            drawCheeks()
            drawEyes()
            drawOval(Color(0xFF1C1917), topLeft = pt(28.4f, 38.1f), size = Size(7.2f * s, 4.8f * s))
            drawSmile(44.5f, 2.8f, Color(0xFF78350F))
        }
        "seal" -> {
            drawPath(bustPath(16f), Color(0xFF64748B))
            drawOval(Color(0xFFF8FAFC), topLeft = pt(17.5f, 34f), size = Size(29f * s, 22f * s))
            drawCheeks()
            drawEyes()
            drawOval(Color(0xFF0F172A), topLeft = pt(28.5f, 38.2f), size = Size(7f * s, 4.6f * s))
            drawSmile(44.5f, 2.5f, Color(0xFF334155))
        }
        "octopus" -> {
            drawPath(bustPath(15f, shoulderY = 54f), Color(0xFF9333EA))
            val suction = Color(0xFFC084FC).copy(alpha = 0.55f)
            drawCircle(suction, 5f * s, pt(20f, 56f))
            drawCircle(suction, 5f * s, pt(32f, 57f))
            drawCircle(suction, 5f * s, pt(44f, 56f))
            drawCheeks(alpha = 0.5f)
            drawEyes()
            drawSmile(42f, 3.5f, Color(0xFF1E1B4B))
        }
        "starfish" -> {
            drawPath(Path().apply {
                moveTo(32f * s, 10f * s); lineTo(39f * s, 24f * s); lineTo(54f * s, 27f * s)
                lineTo(44f * s, 38f * s); lineTo(48f * s, 64f * s); lineTo(16f * s, 64f * s)
                lineTo(20f * s, 38f * s); lineTo(10f * s, 27f * s); lineTo(25f * s, 24f * s); close()
            }, Color(0xFFF59E0B))
            drawPath(bustPath(40f, 22f, 42f, 52f), Color(0xFFFEF3C7))
            drawCheeks(41f, 11.5f, 0.45f)
            drawEyes(35.5f, 6.5f, 2.9f)
            drawSmile(41.5f, 3.5f, Color(0xFF78350F))
        }
        "fox" -> {
            drawPath(Path().apply { moveTo(14f * s, 13f * s); lineTo(27f * s, 22f * s); lineTo(14f * s, 33f * s); close() }, Color(0xFFEA580C))
            drawPath(Path().apply { moveTo(50f * s, 13f * s); lineTo(37f * s, 22f * s); lineTo(50f * s, 33f * s); close() }, Color(0xFFEA580C))
            drawPath(bustPath(17f), Color(0xFFEA580C))
            drawPath(bustPath(42f, 14f, 50f, 52f), Color(0xFFFFF7ED))
            drawCheeks(dx = 13f)
            drawEyes()
            drawPath(Path().apply { moveTo(29f * s, 40.5f * s); lineTo(32f * s, 43.8f * s); lineTo(35f * s, 40.5f * s); close() }, Color(0xFF1C1917))
        }
        "cat" -> {
            drawPath(Path().apply { moveTo(14f * s, 14f * s); lineTo(26f * s, 22f * s); lineTo(14f * s, 32f * s); close() }, Color(0xFF334155))
            drawPath(Path().apply { moveTo(50f * s, 14f * s); lineTo(38f * s, 22f * s); lineTo(50f * s, 32f * s); close() }, Color(0xFF334155))
            drawPath(bustPath(17f), Color(0xFF334155))
            drawPath(bustPath(40f, 22f, 42f, 52f), Color(0xFFF8FAFC))
            drawCheeks(alpha = 0.45f)
            drawEyes()
            drawPath(Path().apply { moveTo(29.5f * s, 40.2f * s); lineTo(32f * s, 42.6f * s); lineTo(34.5f * s, 40.2f * s); close() }, Color(0xFFFB7185))
        }
        "bear" -> {
            drawCircle(Color(0xFF78350F), 7f * s, pt(17f, 21f))
            drawCircle(Color(0xFF78350F), 7f * s, pt(47f, 21f))
            drawCircle(Color(0xFFD97706), 3.6f * s, pt(17f, 21f))
            drawCircle(Color(0xFFD97706), 3.6f * s, pt(47f, 21f))
            drawPath(bustPath(16f), Color(0xFF92400E))
            drawOval(Color(0xFFFEF3C7), topLeft = pt(19f, 34f), size = Size(26f * s, 20f * s))
            drawCheeks()
            drawEyes(35f)
            drawOval(Color(0xFF1C1917), topLeft = pt(28.4f, 37.6f), size = Size(7.2f * s, 4.8f * s))
            drawSmile(44.5f, 2.8f, Color(0xFF78350F))
        }
        else -> {
            drawLine(Color(0xFF2563EB), pt(32f, 10f), pt(32f, 18f), strokeWidth = 2.6f * s, cap = StrokeCap.Round)
            drawCircle(Color(0xFF38BDF8), 3.2f * s, pt(32f, 9.5f))
            drawRoundRect(Color(0xFF2563EB), topLeft = pt(13f, 18f), size = Size(38f * s, 46f * s), cornerRadius = CornerRadius(14f * s))
            drawRoundRect(Color(0xFF0F172A), topLeft = pt(18f, 27f), size = Size(28f * s, 17f * s), cornerRadius = CornerRadius(8f * s))
            drawCircle(Color(0xFF38BDF8), 3.2f * s, pt(25.5f, 35.5f))
            drawCircle(Color(0xFF38BDF8), 3.2f * s, pt(38.5f, 35.5f))
            drawCircle(Color.White, 1.1f * s, pt(24.5f, 34.5f))
            drawCircle(Color.White, 1.1f * s, pt(37.5f, 34.5f))
            drawRoundRect(Color(0xFF93C5FD), topLeft = pt(25f, 50f), size = Size(14f * s, 3.2f * s), cornerRadius = CornerRadius(1.6f * s))
        }
    }
}

private data class ConnectorTileSpec(
    val drawableRes: Int,
    val tileBgHex: String,
    val insetRatio: Float
)

private val connectorTileSpecs = mapOf(
    "github" to ConnectorTileSpec(R.drawable.ic_connector_github, "#FFFFFF", 0.16f),
    "vercel" to ConnectorTileSpec(R.drawable.ic_connector_vercel, "#09090B", 0.22f),
    "cloudflare" to ConnectorTileSpec(R.drawable.ic_connector_cloudflare, "#FFFFFF", 0.12f),
    "supabase" to ConnectorTileSpec(R.drawable.ic_connector_supabase, "#16221C", 0.19f),
    "neon" to ConnectorTileSpec(R.drawable.ic_connector_neon, "#0C1714", 0.19f),
    "netlify" to ConnectorTileSpec(R.drawable.ic_connector_netlify, "#FFFFFF", 0.17f),
    "gitlab" to ConnectorTileSpec(R.drawable.ic_connector_gitlab, "#FFFFFF", 0.15f),
    "context7" to ConnectorTileSpec(R.drawable.ic_connector_context7, "#052E23", 0.18f),
    "slack" to ConnectorTileSpec(R.drawable.ic_connector_slack, "#FFFFFF", 0.17f),
    "sentry" to ConnectorTileSpec(R.drawable.ic_connector_sentry, "#FFFFFF", 0.17f),
    "datadog" to ConnectorTileSpec(R.drawable.ic_connector_datadog, "#FFFFFF", 0.14f),
    "posthog" to ConnectorTileSpec(R.drawable.ic_connector_posthog, "#FFFFFF", 0.12f),
    "linear" to ConnectorTileSpec(R.drawable.ic_connector_linear, "#FFFFFF", 0.17f),
    "atlassian" to ConnectorTileSpec(R.drawable.ic_connector_atlassian, "#FFFFFF", 0.18f),
    "notion" to ConnectorTileSpec(R.drawable.ic_connector_notion, "#FFFFFF", 0.16f),
    "clickup" to ConnectorTileSpec(R.drawable.ic_connector_clickup, "#FFFFFF", 0.17f),
    "feishu" to ConnectorTileSpec(R.drawable.ic_connector_feishu, "#FFFFFF", 0.15f),
    "telegram" to ConnectorTileSpec(R.drawable.ic_connector_telegram, "#FFFFFF", 0.12f),
    "discord" to ConnectorTileSpec(R.drawable.ic_connector_discord, "#FFFFFF", 0.16f),
    "google" to ConnectorTileSpec(R.drawable.ic_connector_google, "#FFFFFF", 0.18f),
    "intercom" to ConnectorTileSpec(R.drawable.ic_connector_intercom, "#1F8DED", 0.20f),
    "zendesk" to ConnectorTileSpec(R.drawable.ic_connector_zendesk, "#03363D", 0.21f),
    "composio" to ConnectorTileSpec(R.drawable.ic_connector_composio, "#0F172A", 0.18f),
    "webhook" to ConnectorTileSpec(R.drawable.ic_connector_webhook, "#1E293B", 0.20f),
    "mcp" to ConnectorTileSpec(R.drawable.ic_connector_mcp, "#18181B", 0.19f)
)

/** Official rounded connector brand icon matching desktop `renderBotAppIcon` in `internal/ui/bots_avatars.go`. */
@Composable
fun BotConnectorIcon(
    kind: String,
    size: Dp = 36.dp,
    modifier: Modifier = Modifier
) {
    val pal = LocalCovePalette.current
    val spec = connectorTileSpecs[kind.trim().lowercase()] ?: connectorTileSpecs.getValue("mcp")
    val shape = RoundedCornerShape(size * 0.26f)
    val rawInner = size * (1f - 2f * spec.insetRatio)
    val inner = if (rawInner < 10.dp) size * 0.7f else rawInner

    Box(
        modifier = modifier
            .size(size)
            .clip(shape)
            .background(parseHexColor(spec.tileBgHex))
            .border(1.dp, pal.borderSubtle, shape),
        contentAlignment = Alignment.Center
    ) {
        Image(
            painter = painterResource(id = spec.drawableRes),
            contentDescription = null,
            contentScale = ContentScale.Fit,
            modifier = Modifier.size(inner)
        )
    }
}
