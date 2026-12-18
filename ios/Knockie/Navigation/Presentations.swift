import KnockieCore
import SwiftUI

/// Where the home screen can go: a knock or a browser, by id (the screens look the current record up, so they follow live updates).
enum Route: Hashable {
    case knock(String)
    case session(String)
}

/// What a confirmation to end access is about.
enum PendingEnd: Identifiable {
    case session(KnockSession)
    case grant(Grant, of: KnockSession)

    var id: String {
        switch self {
        case .session(let session): session.id
        case .grant(let grant, let session): session.id + "/" + grant.app
        }
    }
}

enum ServerTab {
    case access, history, settings
}

/// Navigation and presentations shared by the selected server's tabs.
@MainActor
@Observable
final class Presentations {
    /// The request whose "Let In" options (how long, how far, whether to remember them) are being chosen. A plain "Let In" never sets this: it answers at once
    /// with the server's saved defaults.
    var letInOptions: KnockRequest?
    var isPairingAnother = false
    var isConfirmingEndAll = false
    /// A whole session or one grant that is about to be ended, until the person confirms
    var confirmingEnd: PendingEnd?
    /// A pairing proposed by a link opened outside the app
    var incoming: PairingProposal?
    var path: [Route] = []
    var tab = ServerTab.access

    func showAccess() {
        tab = .access
        path.removeAll()
        letInOptions = nil
        confirmingEnd = nil
        isConfirmingEndAll = false
    }
}
