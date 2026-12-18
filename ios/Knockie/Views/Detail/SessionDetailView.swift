import KnockieCore
import SwiftUI

/// Everything the server knows about one browser that is in: where from, what it is let into and until when, what it did.
struct SessionDetailView: View {
    let sessionID: String
    let model: ServerModel
    let presentations: Presentations

    private var session: KnockSession? { model.sessions.first { $0.id == sessionID } }

    var body: some View {
        if let session {
            Form {
                Section("Browser") {
                    if let ip = session.lastIP ?? session.ip, !ip.isEmpty { DetailRow("Address", ip, isMonospaced: true) }
                    if let country = session.country, let name = Place.countryName(country) {
                        DetailRow("Country", [Place.flag(country: country), name].compactMap { $0 }.joined(separator: " "))
                    }
                    if let browser = session.client?.browser { DetailRow("Browser", browser) }
                    if let system = session.client?.system { DetailRow("System", system) }
                    if let device = session.client?.device { DetailRow("Device", device) }
                }
                Section {
                    ForEach(session.grants) { grant in
                        GrantRow(grant: grant, session: session, model: model, presentations: presentations)
                    }
                } header: {
                    Text("Let into")
                } footer: {
                    if session.grants.count > 1 { Text("Each one runs out on its own. Swipe or hold to end just that one.") }
                }
                Section("Activity") {
                    DetailRow("Let in", Format.absoluteAndRelative(session.createdAt))
                    if let seen = session.lastSeenAt { DetailRow("Last seen", Format.absoluteAndRelative(seen)) }
                    if let requests = session.requests { DetailRow("Requests", String(requests)) }
                    if let place = Self.lastPlace(session) { DetailRow("Last request", place, isMonospaced: true) }
                    if let by = session.approvedBy { DetailRow("Approved by", by) }
                }
                if model.canApprove {
                    Section {
                        Button("End Session", role: .destructive) { presentations.confirmingEnd = .session(session) }
                            .disabled(model.ending.contains(session.id))
                    } footer: {
                        Text("The browser sees the gate again and has to ask again.")
                    }
                }
                if let failure = model.sessionFailure {
                    Section { Text(Format.message(failure)).foregroundStyle(.red) }
                }
            }
            .navigationTitle(session.host ?? session.grants.first.map(Format.title(of:)) ?? "")
            .brandBackground()
            .navigationBarTitleDisplayMode(.inline)
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollContent)
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollIndicators)
        } else {
            ContentUnavailableView("This browser is no longer in", systemImage: "person.crop.circle.badge.xmark", description: Text("Its access ran out or was ended."))
        }
    }

    private static func lastPlace(_ session: KnockSession) -> String? {
        guard let host = session.lastHost else { return nil }
        return host + (session.lastPath ?? "")
    }
}

private struct GrantRow: View {
    let grant: Grant
    let session: KnockSession
    let model: ServerModel
    let presentations: Presentations

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label(Format.title(of: grant), systemImage: grant.coversEverything ? "square.grid.2x2" : "macwindow").font(.headline)
            Text("Until \(Format.absolute(grant.expiresAt)) · \(Format.remaining(until: grant.expiresAt))").font(.subheadline).foregroundStyle(.secondary)
            if let by = grant.approvedByName { Text("Approved by \(by)").font(.footnote).foregroundStyle(.secondary) }
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if model.canApprove, session.grants.count > 1 {
                Button("End", systemImage: "xmark.circle", role: .destructive) { presentations.confirmingEnd = .grant(grant, of: session) }
            }
        }
        .contextMenu {
            if model.canApprove, session.grants.count > 1 {
                Button("End \(Format.title(of: grant))", systemImage: "xmark.circle", role: .destructive) { presentations.confirmingEnd = .grant(grant, of: session) }
            }
        }
        .accessibilityElement(children: .combine)
    }
}
