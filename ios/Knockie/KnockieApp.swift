import KnockieCore
import SwiftUI

@main
struct KnockieApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @Environment(\.scenePhase) private var scenePhase
    private let context = AppContext.shared

    var body: some Scene {
        WindowGroup {
            RootView(app: context.app, demo: context.demo)
                .onChange(of: scenePhase) { _, phase in
                    switch phase {
                    case .active: activate()
                    case .background: context.app.stop()
                    default: break
                    }
                }
        }
    }

    private func activate() {
        guard context.demo == nil else { return }
        context.app.start()
        Task {
            await context.app.refreshAll()
            await PushSetup.registerIfAllowed(askIfNeeded: !context.app.servers.isEmpty)
        }
    }
}
