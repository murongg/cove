package dev.cove.mobile.ui.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.cove.mobile.store.CoveStore
import dev.cove.mobile.store.CoveUiState
import dev.cove.mobile.ui.components.CovePrimaryButton
import dev.cove.mobile.ui.theme.LocalCoveL10n
import dev.cove.mobile.ui.theme.LocalCovePalette
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun CommitPushSheet(
    store: CoveStore,
    state: CoveUiState,
    threadId: String,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    val thread = state.thread(threadId)
    var message by remember(threadId) { mutableStateOf(thread?.title.orEmpty()) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 22.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            Text(l10n.t("git.commitTitle"), fontSize = 17.sp, fontWeight = FontWeight.Bold, color = pal.text)

            thread?.let { th ->
                Text(
                    text = l10n.tf(
                        "git.commitSummary",
                        mapOf(
                            "branch" to th.branch,
                            "count" to "${th.diffs.size}",
                            "added" to "${th.added}",
                            "deleted" to "${th.deleted}"
                        )
                    ),
                    fontSize = 11.5.sp,
                    fontFamily = FontFamily.Monospace,
                    color = pal.textSecondary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(pal.codeBg)
                        .border(1.dp, pal.borderSubtle, RoundedCornerShape(12.dp))
                        .padding(horizontal = 12.dp, vertical = 9.dp)
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(l10n.t("git.commitMsg"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
                OutlinedTextField(
                    value = message,
                    onValueChange = { message = it },
                    minLines = 3,
                    maxLines = 5,
                    textStyle = LocalTextStyle.current.copy(fontFamily = FontFamily.Monospace, fontSize = 12.5.sp, color = pal.text),
                    shape = RoundedCornerShape(13.dp),
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedContainerColor = pal.background,
                        unfocusedContainerColor = pal.background,
                        focusedBorderColor = pal.borderStrong,
                        unfocusedBorderColor = pal.border
                    ),
                    modifier = Modifier.fillMaxWidth()
                )
            }

            CovePrimaryButton(
                text = l10n.t("git.commitCTA"),
                enabled = message.trim().isNotEmpty(),
                minHeight = 48.dp,
                modifier = Modifier.fillMaxWidth()
            ) {
                val msg = message.trim()
                scope.launch { store.commitAndPush(threadId, msg) }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun CreatePRSheet(
    store: CoveStore,
    state: CoveUiState,
    threadId: String,
    onDismiss: () -> Unit
) {
    val pal = LocalCovePalette.current
    val l10n = LocalCoveL10n.current
    val scope = rememberCoroutineScope()
    val thread = state.thread(threadId)
    var prTitle by remember(threadId) { mutableStateOf(thread?.title.orEmpty()) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = pal.surface,
        contentColor = pal.text,
        shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 18.dp)
                .padding(bottom = 22.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            Text(l10n.t("git.prTitle"), fontSize = 17.sp, fontWeight = FontWeight.Bold, color = pal.text)

            thread?.let { th ->
                Text(
                    text = "${th.branch}  →  ${th.baseBranch}",
                    fontSize = 12.sp,
                    fontFamily = FontFamily.Monospace,
                    color = pal.textSecondary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(pal.codeBg)
                        .border(1.dp, pal.borderSubtle, RoundedCornerShape(12.dp))
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(l10n.t("git.prName"), fontSize = 11.5.sp, fontWeight = FontWeight.SemiBold, color = pal.textMuted)
                OutlinedTextField(
                    value = prTitle,
                    onValueChange = { prTitle = it },
                    singleLine = true,
                    shape = RoundedCornerShape(12.dp),
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedContainerColor = pal.background,
                        unfocusedContainerColor = pal.background,
                        focusedBorderColor = pal.borderStrong,
                        unfocusedBorderColor = pal.border,
                        focusedTextColor = pal.text,
                        unfocusedTextColor = pal.text
                    ),
                    modifier = Modifier.fillMaxWidth()
                )
            }

            CovePrimaryButton(
                text = l10n.t("git.prCTA"),
                enabled = prTitle.trim().isNotEmpty(),
                minHeight = 48.dp,
                modifier = Modifier.fillMaxWidth()
            ) {
                val title = prTitle.trim()
                scope.launch { store.createPullRequest(threadId, title) }
            }
        }
    }
}
