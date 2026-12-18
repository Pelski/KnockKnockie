import KnockieCore
import os
import UIKit
import UserNotifications

/// Receives what only the app delegate gets: the device token, and (as the notification centre's delegate) taps on notifications and notifications that arrive
/// while the app is in front.
final class AppDelegate: NSObject, UIApplicationDelegate {
    private let responder = NotificationResponder()
    private static let log = Logger(subsystem: "media.togi.knockknockie", category: "push")

    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = responder
        KnockNotificationActions.register()
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        guard let environment = PushSetup.environment else {
            Self.log.info("This build has no push entitlement; not registering the token")
            return
        }
        AppContext.shared.app.registerPush(token: deviceToken, environment: environment)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: any Error) {
        Self.log.info("Remote notification registration failed: \(String(describing: error), privacy: .public)")
    }
}

/// The knock notification's actions on this side.
@MainActor
enum KnockNotificationActions {
    static func register() {
        let category = UNNotificationCategory(
            identifier: KnockNotification.category,
            actions: [
                UNNotificationAction(identifier: KnockNotification.approveAction, title: String(localized: "Let In"), options: [.authenticationRequired]),
                UNNotificationAction(identifier: KnockNotification.denyAction, title: String(localized: "Refuse"), options: [.destructive]),
            ],
            intentIdentifiers: [],
            options: []
        )
        UNUserNotificationCenter.current().setNotificationCategories([category])
    }

    private static let log = Logger(subsystem: "media.togi.knockknockie", category: "action")

    /// Carries out "Let in" or "Refuse" in the background. A failure is told in a notification of its own: the person tapped a button on the Lock Screen and
    /// sees nothing else.
    static func answer(actionID: String, payload: KnockNotification.Payload) async {
        let task = UIApplication.shared.beginBackgroundTask(withName: "knock-decision")
        defer { UIApplication.shared.endBackgroundTask(task) }
        do {
            try await AppContext.shared.responder(canApproveHere: SystemPresence.canProvePresence).respond(actionID: actionID, payload: payload)
        } catch {
            let failure = KnockFailure(error)
            log.info("Decision from notification failed: \(String(describing: failure), privacy: .public)")
            let content = UNMutableNotificationContent()
            content.title = actionID == KnockNotification.approveAction ? String(localized: "Couldn't let them in") : String(localized: "Couldn't refuse")
            content.body = [payload.host, Format.message(failure)].compactMap { $0 }.joined(separator: ": ")
            content.sound = .default
            content.threadIdentifier = "knock-failure"
            // A tap on it leads to the knock itself.
            content.userInfo = [KnockNotification.openKey: payload.requestID]
            try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "knock-failure-\(payload.requestID)", content: content, trigger: nil))
        }
    }
}

/// The notification centre's delegate. The completion handlers are answered on the main thread: UIKit takes its snapshot from the one of a tap and asserts
/// that it runs there; the `async` forms answer from the cooperative pool.
nonisolated private final class NotificationResponder: NSObject, UNUserNotificationCenterDelegate, Sendable {
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        nonisolated(unsafe) let answer = completionHandler
        // A knock always shows; the screen, if it is open, updates beside it.
        Task { @MainActor in answer([.banner, .list, .sound]) }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        let content = response.notification.request.content
        let actionID = response.actionIdentifier
        nonisolated(unsafe) let done = completionHandler
        let isKnock = content.categoryIdentifier == KnockNotification.category
        let payload = isKnock ? KnockNotification.Payload(userInfo: content.userInfo) : nil
        let openedID = content.userInfo[KnockNotification.openKey] as? String
        Task { @MainActor in
            if actionID == UNNotificationDefaultActionIdentifier {
                if let payload {
                    await AppContext.shared.app.open(requestID: payload.requestID, deviceID: payload.deviceID)
                } else if let openedID {
                    await AppContext.shared.app.open(requestID: openedID)
                }
            } else if let payload {
                await KnockNotificationActions.answer(actionID: actionID, payload: payload)
            }
            done()
        }
    }
}
