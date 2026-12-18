import KnockieCore
import SwiftUI

/// One line of the history: what happened, to which application, from where, when.
struct EntryRowView: View {
    let entry: LogEntry

    var body: some View {
        let outcome = entry.resolvedOutcome
        Label {
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline) {
                    Text(entry.app.name).font(.body)
                    Spacer(minLength: 8)
                    if entry.count > 1 { Text("×\(entry.count)").font(.footnote.monospacedDigit()).foregroundStyle(.secondary) }
                    Text(Format.time(entry.at)).font(.footnote.monospacedDigit()).foregroundStyle(.secondary)
                }
                Text(Self.detail(entry)).font(.footnote).foregroundStyle(.secondary)
                if let status = entry.refusalStatus() { Text(status.line).font(.footnote).foregroundStyle(status.color) }
            }
        } icon: {
            Image(systemName: EntryStyle.symbol(outcome)).foregroundStyle(EntryStyle.color(outcome))
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: "\(EntryStyle.title(outcome)), \(entry.app.name)"))
        .accessibilityValue(Text(verbatim: ([Self.detail(entry), Format.time(entry.at)] + [entry.refusalStatus()?.line].compactMap { $0 }).joined(separator: ", ")))
    }

    /// "🇵🇱 198.51.100.7 · Safari, iPhone"; for a scan the path comes first.
    static func detail(_ entry: LogEntry) -> String {
        let lead = entry.kind == .other ? entry.path : nil
        let place = entry.app.name == entry.host ? nil : entry.host
        let parts = [lead, place, Place.line(ip: entry.ip, country: entry.country), Format.client(entry.client)].compactMap { $0 }
        return parts.isEmpty ? EntryStyle.title(entry.resolvedOutcome) : parts.joined(separator: " · ")
    }
}
