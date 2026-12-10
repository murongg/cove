import ActivityKit
import Foundation

/// Coordinates iOS Live Activities (Dynamic Island & Lock Screen) with CoveStore's live counts.
/// Gracefully no-ops in unit tests or when the user disables Live Activities in Settings.
@MainActor
public final class CoveLiveActivityManager {
    private var currentActivityID: String?

    public init() {}

    public func sync(
        enabled: Bool,
        host: HostProfile,
        runningCount: Int,
        pendingApprovalCount: Int,
        headline: String,
        activeRepo: String,
        activeBranch: String,
        activeProvider: String
    ) {
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }

        if !enabled || (runningCount == 0 && pendingApprovalCount == 0) {
            endAll()
            return
        }

        let state = CoveLiveActivityAttributes.ContentState(
            runningCount: runningCount,
            pendingApprovalCount: pendingApprovalCount,
            headline: headline,
            activeRepo: activeRepo,
            activeBranch: activeBranch,
            activeProvider: activeProvider,
            latencyMs: host.latencyMs,
            progress: pendingApprovalCount > 0 ? 0.65 : 0.45
        )

        if let existingID = currentActivityID ?? Activity<CoveLiveActivityAttributes>.activities.first?.id {
            currentActivityID = existingID
            Task.detached {
                await Self.updateActivity(id: existingID, state: state)
            }
            return
        }

        let attributes = CoveLiveActivityAttributes(
            hostName: host.name,
            tailscaleHost: host.tailscaleHost
        )
        do {
            // Use local Live Activity updates (`pushType: nil`) so Dynamic Island & Lock Screen
            // work immediately on Personal Developer Team builds without APNs push entitlements.
            let requested = try Activity.request(
                attributes: attributes,
                content: ActivityContent(state: state, staleDate: nil),
                pushType: nil
            )
            currentActivityID = requested.id
        } catch {
            // Live Activities require a host app context; silently ignore in headless/test runs.
        }
    }

    public func endAll() {
        currentActivityID = nil
        Task.detached {
            await Self.endAllActivities()
        }
    }

    // Performing ActivityKit async mutations inside nonisolated helpers avoids sending
    // non-Sendable Activity<T> references across MainActor boundaries under Swift 6.
    nonisolated private static func updateActivity(id: String, state: CoveLiveActivityAttributes.ContentState) async {
        guard let activity = Activity<CoveLiveActivityAttributes>.activities.first(where: { $0.id == id }) else {
            return
        }
        await activity.update(ActivityContent(state: state, staleDate: nil))
    }

    nonisolated private static func endAllActivities() async {
        for activity in Activity<CoveLiveActivityAttributes>.activities {
            await activity.end(nil, dismissalPolicy: .immediate)
        }
    }
}
