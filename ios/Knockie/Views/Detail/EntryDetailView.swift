import KnockieCore
import SwiftUI

/// Everything the server knows about one line of the history.
struct EntryDetailView: View {
    let snapshot: LogEntry
    let model: ServerModel

    init(entry: LogEntry, model: ServerModel) {
        snapshot = entry
        self.model = model
    }

    /// The entry as the server says it now (a refusal can be taken back while this is open).
    private var entry: LogEntry { model.entries.first { $0.id == snapshot.id } ?? snapshot }

    var body: some View {
        Form {
            Section {
                Label(EntryStyle.title(entry.resolvedOutcome), systemImage: EntryStyle.symbol(entry.resolvedOutcome))
                    .foregroundStyle(EntryStyle.color(entry.resolvedOutcome))
                    .font(.headline)
                DetailRow("When", Format.absoluteAndRelative(entry.at))
                if entry.count > 1 { DetailRow("Times", "\(entry.count)") }
                if let by = entry.decidedBy { DetailRow("Decided by", by) }
                if let at = entry.decidedAt { DetailRow("Decided", Format.absoluteAndRelative(at)) }
                if entry.resolvedOutcome == .letIn, let ttl = entry.ttlSeconds { DetailRow("Let in for", Format.span(seconds: ttl)) }
                if let scope = entry.scope { DetailRow("Covered", scope == .all ? String(localized: "Everything") : String(localized: "Only this application")) }
            }
            if let status = entry.refusalStatus() {
                Section {
                    switch status {
                    case .blocked(let until):
                        Label("Blocked until \(Format.time(until))", systemImage: "nosign").foregroundStyle(.orange)
                        if let id = entry.requestID, model.canTakeBack(id) {
                            Button("Let Them Ask Again") { Task { await model.takeBack(requestID: id) } }
                                .disabled(model.takingBack.contains(id))
                        }
                    case .takenBack(let by, let at):
                        Label("Refusal taken back", systemImage: "arrow.uturn.backward.circle")
                        if let by { DetailRow("Taken back by", by) }
                        if let at { DetailRow("Taken back", Format.absoluteAndRelative(at)) }
                    }
                } footer: {
                    if case .blocked = status {
                        Text("The browser can knock again at once. Nothing is let in.")
                    }
                    if let failure = model.takeBackFailure { Text(Format.message(failure)).foregroundStyle(.red) }
                }
            }
            Section("Application") {
                DetailRow("Application", entry.app.name)
                if entry.app.id != entry.app.name && entry.app.id != entry.host { DetailRow("Application ID", entry.app.id, isMonospaced: true) }
                DetailRow("Host", entry.host)
                if let path = entry.path, !path.isEmpty { DetailRow("Path", path, isMonospaced: true) }
            }
            Section("Who") {
                if let ip = entry.ip, !ip.isEmpty { DetailRow("Address", ip, isMonospaced: true) }
                if let country = entry.country, let name = Place.countryName(country) {
                    DetailRow("Country", [Place.flag(country: country), name].compactMap { $0 }.joined(separator: " "))
                }
                if let browser = entry.client?.browser { DetailRow("Browser", browser) }
                if let system = entry.client?.system { DetailRow("System", system) }
                if let device = entry.client?.device { DetailRow("Device", device) }
            }
        }
        .navigationTitle(entry.app.name)
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// How an outcome looks: its words, its symbol and its colour (green for let in, red for refused, orange for the odd ones).
enum EntryStyle {
    static func title(_ outcome: LogEntry.Outcome) -> String {
        switch outcome {
        case .letIn: String(localized: "outcome.letIn")
        case .denied: String(localized: "outcome.denied")
        case .expired: String(localized: "outcome.expired")
        case .withdrawn: String(localized: "outcome.withdrawn")
        case .refused: String(localized: "outcome.refused")
        case .blocked: String(localized: "outcome.blocked")
        }
    }

    static func symbol(_ outcome: LogEntry.Outcome) -> String {
        switch outcome {
        case .letIn: "checkmark.circle.fill"
        case .denied: "xmark.circle.fill"
        case .expired: "hourglass"
        case .withdrawn: "arrow.uturn.backward.circle"
        case .refused: "hand.raised.fill"
        case .blocked: "nosign"
        }
    }

    static func color(_ outcome: LogEntry.Outcome) -> Color {
        switch outcome {
        case .letIn: .green
        case .denied: .red
        case .expired, .withdrawn: .secondary
        case .refused, .blocked: .orange
        }
    }
}
