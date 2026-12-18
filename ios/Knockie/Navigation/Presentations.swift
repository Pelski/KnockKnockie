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

/// What is presented over the home screen. The attempts sheet is always up, so every other sheet and dialog of the home screen is presented from it:
/// a view under a presented sheet cannot present anything itself. Both the home list and the sheet read and write this.
@MainActor
@Observable
final class Presentations {
    /// The request "Let in" is being chosen for
    var letIn: KnockRequest?
    var isShowingDevice = false
    var isPairingAnother = false
    var isConfirmingEndAll = false
    /// A whole session or one grant that is about to be ended, until the person confirms
    var confirmingEnd: PendingEnd?
    /// A pairing proposed by a link opened outside the app
    var incoming: PairingProposal?
    var path: [Route] = []
    var detent = PresentationDetent.height(Presentations.restingHeight)

    /// How far content has to stop short of the bottom edge so its last row can be scrolled clear of the resting sheet.
    static var contentClearance: CGFloat { restingHeight + 24 }

    /// The height at which the attempts sheet rests: its handle, title and count.
    static let restingHeight: CGFloat = 78
    static var resting: PresentationDetent { .height(restingHeight) }
}
