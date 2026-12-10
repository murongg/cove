import Foundation

/// Snapshot payload returned by `GET /api/v1/snapshot` on `cove serve`.
public struct WorkspaceSnapshot: Sendable {
    public var host: HostProfile
    public var repos: [HostRepo]
    public var agents: [HostAgent]
    public var threads: [AgentThread]
    public var approvals: [ApprovalGate]

    public init(
        host: HostProfile,
        repos: [HostRepo],
        agents: [HostAgent],
        threads: [AgentThread],
        approvals: [ApprovalGate]
    ) {
        self.host = host
        self.repos = repos
        self.agents = agents
        self.threads = threads
        self.approvals = approvals
    }
}

/// Transport abstraction between Cove Mobile and `cove serve`.
public protocol CoveBackendClient: Sendable {
    func fetchSnapshot(refreshDiffs: Bool) async throws -> WorkspaceSnapshot
    func listDirectory(path: String) async throws -> HostDirListing
    func registerRepo(path: String) async throws -> HostRepo
    func answerQuestion(threadID: String, questionID: String, answers: [AgentQuestionAnswer]?) async throws
    func resolveApproval(id: String, decision: ApprovalDecision) async throws
    func sendMessage(threadID: String, text: String, chips: [ComposerChip], mode: PermissionMode) async throws -> String
    func cancelThread(threadID: String) async throws
    func createThread(draft: NewTaskDraft) async throws -> AgentThread
    func updateThreadModel(threadID: String, modelID: String, modelLabel: String, effort: String) async throws -> AgentThread
    func deleteThread(threadID: String, removeWorktree: Bool) async throws
    func commitAndPush(threadID: String, message: String) async throws
    func createPullRequest(threadID: String, title: String) async throws -> String
    func fetchDevices() async throws -> [PairedDeviceInfo]
    func revokeDevice(id: String) async throws
    func pairHost(qrPayload: String) async throws -> HostProfile
}

public extension CoveBackendClient {
    func cancelThread(threadID: String) async throws {}
    func fetchDevices() async throws -> [PairedDeviceInfo] { [] }
    func revokeDevice(id: String) async throws {}
}
