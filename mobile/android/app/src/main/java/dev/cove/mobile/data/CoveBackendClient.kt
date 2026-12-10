package dev.cove.mobile.data

import dev.cove.mobile.model.*

data class WorkspaceSnapshot(
    val host: HostProfile,
    val repos: List<HostRepo>,
    val agents: List<HostAgent>,
    val threads: List<AgentThread>,
    val approvals: List<ApprovalGate>
)

interface CoveBackendClient {
    suspend fun fetchSnapshot(refreshDiffs: Boolean = false): WorkspaceSnapshot
    suspend fun fetchThread(id: String): AgentThread
    suspend fun fetchThreadDiffs(id: String): List<DiffFile>
    suspend fun listDirectory(path: String = ""): HostDirListing
    suspend fun registerRepo(path: String): HostRepo
    suspend fun answerQuestion(threadID: String, questionID: String, answers: List<AgentQuestionAnswer>?)
    suspend fun resolveApproval(id: String, decision: ApprovalDecision)
    suspend fun sendMessage(
        threadID: String,
        text: String,
        chips: List<ComposerChip>,
        mode: PermissionMode
    ): String

    suspend fun cancelThread(threadID: String) {}
    suspend fun createThread(draft: NewTaskDraft): AgentThread
    suspend fun updateThreadModel(
        threadID: String,
        modelID: String,
        modelLabel: String,
        effort: String
    ): AgentThread

    suspend fun deleteThread(threadID: String, removeWorktree: Boolean)
    suspend fun commitAndPush(threadID: String, message: String)
    suspend fun createPullRequest(threadID: String, title: String): String
    suspend fun fetchDevices(): List<PairedDeviceInfo> = emptyList()
    suspend fun revokeDevice(id: String) {}
}
