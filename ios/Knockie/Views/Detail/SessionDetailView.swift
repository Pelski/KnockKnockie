import KnockieCore
import SwiftUI

/// Everything the server knows about one browser that is in: where from, what it is let into and until when, what it did.
struct SessionDetailView: View {
    let sessionID: String
    let model: ServerModel
    let presentations: Presentations

    /// The text being typed while the name is edited; `nil` when it is not.
    @State private var draft: String?
    @FocusState private var isFocused: Bool

    private var session: KnockSession? { model.sessions.first { $0.id == sessionID } }

    var body: some View {
        if let session {
            Form {
                nameSection(session)
                Section("Browser") {
                    if let ip = session.lastIP ?? session.ip, !ip.isEmpty { DetailRow("Address", ip, isMonospaced: true) }
                    if let country = session.country, let name = Place.countryName(country) {
                        DetailRow("Country", [Place.flag(country: country), name].compactMap { $0 }.joined(separator: " "))
                    }
                    if let browser = session.client?.browser { DetailRow("Browser", browser) }
                    if let system = session.client?.system { DetailRow("System", system) }
                    if let device = session.client?.device { DetailRow("Device", device) }
                    if let binding = Self.binding(session) { DetailRow("Restriction", binding) }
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
        } else {
            ContentUnavailableView("This browser is no longer in", systemImage: "person.crop.circle.badge.xmark", description: Text("Its access ran out or was ended."))
                // A session that was ended or ran out has nothing left to show: go back to the list.
                .task { presentations.path.removeAll { $0 == .session(sessionID) } }
        }
    }

    /// The name the person gave this browser, kept on this phone only. Editing is in place: type, then Save, Cancel or Clear.
    @ViewBuilder
    private func nameSection(_ session: KnockSession) -> some View {
        let name = model.name(of: session)
        Section {
            if draft == nil {
                HStack {
                    if let name {
                        Text(verbatim: name).accessibilityIdentifier("session.name.value")
                    } else {
                        Text("Not set").foregroundStyle(.secondary).accessibilityIdentifier("session.name.value")
                    }
                    Spacer()
                    Button("Edit") { draft = name ?? "" }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("Edit session name")
                        .accessibilityIdentifier("session.name.edit")
                }
            } else {
                TextField("Session name", text: Binding(get: { draft ?? "" }, set: { draft = String($0.prefix(SessionName.maximumLength)) }))
                    .focused($isFocused)
                    .submitLabel(.done)
                    .onSubmit { save(session) }
                    .onAppear { isFocused = true }
                    .accessibilityIdentifier("session.name.field")
                Button("Save") { save(session) }.accessibilityIdentifier("session.name.save")
                Button("Cancel") { draft = nil }.accessibilityIdentifier("session.name.cancel")
                if name != nil {
                    Button("Clear Name", role: .destructive) {
                        model.rename(session, to: nil)
                        draft = nil
                    }
                    .accessibilityIdentifier("session.name.clear")
                }
            }
        } header: {
            Text("Session name")
        } footer: {
            Text("Only on this phone")
        }
    }

    private func save(_ session: KnockSession) {
        model.rename(session, to: draft)
        draft = nil
    }

    /// "Only from 198.51.100.7" or "Only from network 198.51.100.0/24"; nil when the session is not bound.
    private static func binding(_ session: KnockSession) -> String? {
        guard let ip = session.bindIP, !ip.isEmpty else { return nil }
        switch session.bind {
        case .address: return String(localized: "Only from \(ip)")
        case .network: return String(localized: "Only from network \(SessionBind.network(of: ip) ?? ip)")
        case .off, nil: return nil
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
