import KnockieCore
import SwiftUI

/// What the app is made of: the real keychain and network, or in demo mode (launch argument `-KnockieDemo <scenario>`) an in-memory key and a fake server.
@MainActor
final class AppContext {
    static let shared = AppContext()

    let app: AppModel
    let store: any ServerStore
    let keys: any KeyStore
    let transport: any HTTPTransport
    let demo: DemoScenario?
    #if DEBUG
    private let demoServers: DemoServers?
    #endif
    private var hasBooted = false

    private init() {
        let name = UIDevice.current.name
        #if DEBUG
        let scenario = DemoScenario(rawValue: UserDefaults.standard.string(forKey: "KnockieDemo") ?? "")
        #else
        let scenario: DemoScenario? = nil
        #endif
        demo = scenario
        // Per server, how long and how far a plain "Let In" lets a browser in. In demo mode it lives in memory only, so no demo or UI test reads or writes the person's real settings.
        let approvalDefaults: any ApprovalDefaultsStore
        // The names given to browsers that are in stay on this phone, in the same way: in memory only in demo mode.
        let sessionNames: any SessionNameStore
        #if DEBUG
        if let scenario {
            let servers = DemoServers(scenario: scenario)
            demoServers = servers
            store = MemoryServerStore()
            keys = MemoryKeyStore()
            approvalDefaults = MemoryApprovalDefaultsStore()
            sessionNames = MemorySessionNameStore()
            transport = servers
        } else {
            demoServers = nil
            store = FileServerStore.standard()
            keys = KeychainKeyStore()
            approvalDefaults = UserDefaultsApprovalDefaultsStore(.standard)
            sessionNames = UserDefaultsSessionNameStore(.standard)
            transport = URLSessionTransport()
        }
        #else
        store = FileServerStore.standard()
        keys = KeychainKeyStore()
        approvalDefaults = UserDefaultsApprovalDefaultsStore(.standard)
        sessionNames = UserDefaultsSessionNameStore(.standard)
        transport = URLSessionTransport()
        #endif
        app = AppModel(store: store, keys: keys, transport: transport, approvalDefaults: approvalDefaults, sessionNames: sessionNames, deviceName: name)
        if scenario == nil {
            app.presence = SystemPresence()
            app.notifications = SystemNotifications()
        } else {
            // Demo mode (debug builds only) has no one to ask.
            app.presence = NoPresence()
        }
    }

    /// First screen: in demo mode (debug builds) the demo servers are paired and filled in before anything shows.
    func boot() async {
        guard !hasBooted else { return }
        hasBooted = true
        #if DEBUG
        if let demoServers { await demoServers.populate(app) }
        #endif
    }

    /// The notification action path: signs from the payload with the key of the server it came from and posts, without the app coming to the front.
    /// - Parameter canApproveHere: whether the phone can prove its owner is present (see `SystemPresence.canProvePresence`)
    func responder(canApproveHere: Bool) -> KnockNotification.Responder {
        let transport = transport
        return KnockNotification.Responder(servers: store, keys: keys, canApproveHere: { canApproveHere }, backend: { server, key in
            KnockAPI(base: server.address.url, key: key, transport: transport)
        })
    }
}
