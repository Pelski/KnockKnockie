import KnockieCore
import SwiftUI

/// The short descriptions of a knock that more than one screen uses.
enum KnockSummary {
    /// "🇵🇱 198.51.100.7 · Poland · Safari, iPhone": who is asking.
    static func who(_ request: KnockRequest) -> String {
        let parts = [Format.address(ip: request.ip, country: request.country), Format.client(request.client)].compactMap { $0 }
        return parts.isEmpty ? String(localized: "Unknown browser") : parts.joined(separator: " · ")
    }
}

extension KnockSummary {
    /// "🇵🇱 198.51.100.7 · Safari, iPhone": who is asking, in a line that fits a row.
    static func briefWho(_ request: KnockRequest) -> String {
        let parts = [Place.line(ip: request.ip, country: request.country), Format.client(request.client)].compactMap { $0 }
        return parts.isEmpty ? String(localized: "Unknown browser") : parts.joined(separator: " · ")
    }
}

/// What the server knows about this address: how often it knocked today, and whether it was let in before. Shown only when the server says.
struct KnockHints: View {
    let request: KnockRequest

    var body: some View {
        let attempts = request.attemptsFromAddress.flatMap { $0 > 1 ? $0 : nil }
        if attempts != nil || request.letInBefore == true {
            HStack(spacing: 0) {
                if let attempts {
                    Label {
                        Text("\(attempts) tries today")
                    } icon: {
                        Image(systemName: "arrow.counterclockwise").foregroundStyle(.orange)
                    }
                    .frame(maxWidth: .infinity)
                }
                if attempts != nil, request.letInBefore == true {
                    Divider().frame(height: 14)
                }
                if request.letInBefore == true {
                    Label {
                        Text("Known device")
                    } icon: {
                        Image(systemName: "checkmark.circle").foregroundStyle(.green)
                    }
                    .frame(maxWidth: .infinity)
                }
            }
            .frame(maxWidth: .infinity)
            .font(.footnote)
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .combine)
        }
    }
}

/// The application's id, when it says something the name and the host do not: the name is a label, the id is what is signed.
struct AppIDLine: View {
    let request: KnockRequest

    var body: some View {
        if request.app.showsID(host: request.host) {
            Text("ID \(request.app.id)")
                .font(.footnote.monospaced())
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
