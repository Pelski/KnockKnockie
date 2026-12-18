import KnockieCore
import SwiftUI

/// One browser that is in: where from, and one line per grant. Tapping opens the details; swiping ends the session.
struct SessionRowView: View {
    let session: KnockSession
    let model: ServerModel
    let presentations: Presentations

    private var title: String { session.host ?? session.grants.first.map(Format.title(of:)) ?? "" }

    var body: some View {
        NavigationLink(value: Route.session(session.id)) {
            VStack(alignment: .leading, spacing: 4) {
                // A name the person gave the browser leads; the host it came to stays visible under it.
                if let name = model.name(of: session) {
                    Text(verbatim: name).font(.headline)
                    Text(verbatim: title).font(.subheadline)
                } else {
                    Text(verbatim: title).font(.headline)
                }
                Text(Self.who(session)).font(.footnote).foregroundStyle(.secondary)
                ForEach(session.grants) { grant in
                    // Columns: icon and what it covers on the left; the time left and a fixed-width bar on the right.
                    HStack(spacing: 4) {
                        Image(systemName: grant.coversEverything ? "square.grid.2x2" : "macwindow")
                        Text(verbatim: Format.title(of: grant)).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(verbatim: Format.shortRemaining(until: grant.expiresAt)).monospacedDigit()
                        ProgressView(value: Self.fraction(of: grant, in: session))
                            .scaleEffect(x: 1, y: 1.25) // the system bar is 4 pt; 5 pt reads better next to the text
                            .frame(width: 44)
                            .padding(.leading, 4)
                    }
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(Text("\(Format.title(of: grant)) · \(Format.remaining(until: grant.expiresAt))"))
                }
            }
            .padding(.vertical, 2)
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if model.canApprove {
                Button("End", systemImage: "xmark.circle", role: .destructive) { presentations.confirmingEnd = .session(session) }
            }
        }
        .contextMenu {
            if model.canApprove {
                if session.grants.count > 1 {
                    ForEach(session.grants) { grant in
                        Button("End \(Format.title(of: grant))", systemImage: "xmark.circle", role: .destructive) { presentations.confirmingEnd = .grant(grant, of: session) }
                    }
                }
                Button("End Session", systemImage: "xmark.circle", role: .destructive) { presentations.confirmingEnd = .session(session) }
            }
        }
        .accessibilityElement(children: .combine)
    }

    /// The share of the grant still left, counted from when the session started.
    static func fraction(of grant: Grant, in session: KnockSession, now: Date = Date()) -> Double {
        let total = grant.expiresAt.timeIntervalSince(session.createdAt)
        guard total > 0 else { return 0 }
        return min(1, max(0, grant.expiresAt.timeIntervalSince(now) / total))
    }

    static func who(_ session: KnockSession) -> String {
        [Format.address(ip: session.lastIP ?? session.ip, country: session.country), Format.client(session.client)].compactMap { $0 }.joined(separator: " · ")
    }
}
