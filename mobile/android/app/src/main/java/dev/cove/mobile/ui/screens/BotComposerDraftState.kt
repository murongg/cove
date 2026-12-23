package dev.cove.mobile.ui.screens

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue

/**
 * Shared composer draft state for Bot, Group, and Worker chat inputs.
 *
 * Uses [TextFieldValue] with a monotonic [resetKey] so clearing after send drops
 * any active Android IME composing span and remounts a fresh BasicTextField
 * InputConnection after focus dismissal, preventing IMEs from restoring sent text.
 */
internal class BotComposerDraftState {
    var value by mutableStateOf(TextFieldValue(""))
        private set

    var resetKey by mutableIntStateOf(0)
        private set

    val text: String
        get() = value.text

    val canSend: Boolean
        get() = value.text.isNotBlank()

    fun onValueChange(next: TextFieldValue) {
        value = next
    }

    fun insertMention(botName: String) {
        val cur = value.text
        val next = if (cur.endsWith("@")) {
            "$cur$botName "
        } else {
            val prefix = if (cur.isEmpty() || cur.endsWith(" ")) "" else " "
            "$cur$prefix@$botName "
        }
        value = TextFieldValue(text = next, selection = TextRange(next.length))
    }

    /**
     * Dismisses focus/IME first so any pending IME commit runs before clearing,
     * then resets text/selection/composition and advances [resetKey] so queued
     * callbacks from the previous InputConnection cannot repopulate the field.
     */
    fun consumeForSend(dismissFocus: () -> Unit): String? {
        val snapshot = value.text
        if (snapshot.isBlank()) return null
        dismissFocus()
        val finalText = value.text.ifBlank { snapshot }.trim()
        value = TextFieldValue("")
        resetKey += 1
        return finalText.ifEmpty { null }
    }
}
