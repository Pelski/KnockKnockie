import KnockieCore
import LocalAuthentication
import UIKit
import UserNotifications

/// Face ID, or the passcode when Face ID is not there, before a browser is let in.
@MainActor
final class SystemPresence: Presence {
    /// The sentence the system prompt shows: the application (with its id when that says more), host, code, address and how far the approval goes. The same
    /// facts the decision is signed over, so the owner authenticates what is signed.
    static func reason(for approval: ApprovalPrompt) -> String {
        let app = approval.app.showsID(host: approval.host) ? "\(approval.app.name) [\(approval.app.id)]" : approval.app.name
        let what = approval.scope == .all ? String(localized: "everything") : String(localized: "only this application")
        let who = [String(localized: "code \(approval.code)"), approval.ip].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        return String(localized: "Let in \(app) (\(approval.host)): \(what). \(who)")
    }

    /// Whether this phone can ask its owner to prove presence at all: a passcode is set, and the data protected by it is readable now. A notification's
    /// "authentication required" option does nothing on a phone without a passcode, so "Let in" from a notification checks this itself.
    static var canProvePresence: Bool {
        UIApplication.shared.isProtectedDataAvailable && LAContext().canEvaluatePolicy(.deviceOwnerAuthentication, error: nil)
    }

    func confirm(_ approval: ApprovalPrompt) async -> Bool {
        let context = LAContext()
        do {
            return try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: Self.reason(for: approval))
        } catch {
            return false
        }
    }
}

/// Takes the notifications of knocks that are settled off the Lock Screen.
@MainActor
final class SystemNotifications: DeliveredNotifications {
    func removeDelivered(keeping requestIDs: Set<String>) async {
        let center = UNUserNotificationCenter.current()
        let stale = await center.deliveredNotifications().compactMap { notification -> String? in
            let content = notification.request.content
            guard content.categoryIdentifier == KnockNotification.category,
                  let payload = KnockNotification.Payload(userInfo: content.userInfo), !requestIDs.contains(payload.requestID) else { return nil }
            return notification.request.identifier
        }
        if !stale.isEmpty { center.removeDeliveredNotifications(withIdentifiers: stale) }
    }
}

/// Permission for notifications and the device token.
@MainActor
enum PushSetup {
    /// Registers with APNs when notifications are allowed; asks once, when the person has a server paired, if they were never asked.
    static func registerIfAllowed(askIfNeeded: Bool) async {
        let center = UNUserNotificationCenter.current()
        var status = await center.notificationSettings().authorizationStatus
        if status == .notDetermined, askIfNeeded {
            _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
            status = await center.notificationSettings().authorizationStatus
        }
        switch status {
        case .authorized, .provisional, .ephemeral: UIApplication.shared.registerForRemoteNotifications()
        default: break
        }
    }

    /// The environment of this build's tokens; nil when the build was signed without the push entitlement.
    static var environment: PushRegistration.Environment? {
        let profile = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision").flatMap { try? Data(contentsOf: $0) }
        #if targetEnvironment(simulator)
        return PushEnvironmentResolver.resolve(profile: profile, isSimulator: true)
        #else
        return PushEnvironmentResolver.resolve(profile: profile, isSimulator: false)
        #endif
    }
}
