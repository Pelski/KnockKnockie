import KnockieCore
import SwiftUI

/// A short-lived way to undo a refusal without leaving Access.
struct UndoBanner: View {
    let offer: RefusalOffer
    let model: ServerModel
    /// How long it stays
    static let seconds = 8

    var body: some View {
        HStack(spacing: 12) {
            Label {
                Text("Refused \(offer.request.app.name)").lineLimit(1)
            } icon: {
                Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
            }
            Spacer(minLength: 8)
            Button("Undo") { Task { await model.takeBack(requestID: offer.request.id) } }
                .buttonStyle(.bordered)
                .disabled(model.takingBack.contains(offer.request.id))
        }
        .padding()
        .background(.regularMaterial, in: .rect(cornerRadius: 24))
        .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
        .accessibilityElement(children: .contain)
        .task(id: offer.serial) {
            try? await Task.sleep(for: .seconds(Self.seconds))
            guard !Task.isCancelled else { return }
            model.clearRefusalOffer()
        }
    }
}

/// A short-lived note that the server let a browser in for another time than the one chosen.
struct ApprovalNoticeBanner: View {
    let notice: AdjustedApproval
    let model: ServerModel
    /// How long it stays
    static let seconds = 8

    var body: some View {
        HStack(spacing: 12) {
            Label {
                Text("Let in for \(Format.span(seconds: notice.grantedSeconds)), not \(Format.span(seconds: notice.askedSeconds)). The server limits how long an approval lasts.")
            } icon: {
                Image(systemName: "clock.badge.exclamationmark.fill").foregroundStyle(.orange)
            }
            Spacer(minLength: 0)
        }
        .padding()
        .background(.regularMaterial, in: .rect(cornerRadius: 24))
        .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
        .accessibilityElement(children: .combine)
        .task(id: notice.serial) {
            try? await Task.sleep(for: .seconds(Self.seconds))
            guard !Task.isCancelled else { return }
            model.clearApprovalNotice()
        }
    }
}

/// A refusal that still blocks its address: who, until when, and the way to let them ask again.
struct BlockedRowView: View {
    let blocked: BlockedAddress
    let model: ServerModel

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(blocked.app.name).font(.body)
            Text(detail).font(.footnote).foregroundStyle(.secondary)
            Text("Blocked until \(Format.time(blocked.until))").font(.footnote).foregroundStyle(.orange)
            if model.canApprove {
                Button("Let Them Ask Again") { Task { await model.takeBack(requestID: blocked.requestID) } }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(model.takingBack.contains(blocked.requestID))
                    .padding(.top, 4)
            }
        }
        .accessibilityElement(children: .contain)
    }

    private var detail: String {
        [blocked.app.name == blocked.host ? nil : blocked.host, Place.line(ip: blocked.ip, country: blocked.country), Format.client(blocked.client)].compactMap { $0 }.joined(separator: " · ")
    }
}

extension RefusalStatus {
    /// The line under a refused attempt.
    var line: String {
        switch self {
        case .blocked(let until): String(localized: "Blocked until \(Format.time(until))")
        case .takenBack: String(localized: "Refusal taken back")
        }
    }

    var color: Color {
        switch self {
        case .blocked: .orange
        case .takenBack: .secondary
        }
    }
}
