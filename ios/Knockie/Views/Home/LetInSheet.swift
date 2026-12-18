import KnockieCore
import SwiftUI

/// What "Let in" asks: how far the approval goes (only this application, or everything behind the gate) and for how long. Opened from the hero or a row; the
/// application, host and code stay in front of the person while they choose, because that is what the decision is signed over. Nothing is remembered: every
/// approval starts at "only this application" for one hour.
struct LetInSheet: View {
    let request: KnockRequest
    let model: ServerModel
    @State private var scope = ApprovalScope.app
    @State private var duration = LetInDuration.hour
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(request.app.name).font(.headline)
                        if request.app.name != request.host {
                            Text(request.host).font(.subheadline).foregroundStyle(.secondary)
                        }
                        AppIDLine(request: request).multilineTextAlignment(.leading)
                        Text("Code \(request.code) · \(KnockSummary.who(request))")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                    .accessibilityElement(children: .combine)
                }
                Section {
                    Picker("Let In", selection: $scope) {
                        ScopeLabel(title: String(localized: "Only \(request.app.name)"), detail: scopeDetail).tag(ApprovalScope.app)
                        ScopeLabel(title: String(localized: "Everything"), detail: String(localized: "Every application behind this gate")).tag(ApprovalScope.all)
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                } header: {
                    Text("Let in")
                } footer: {
                    if scope == .all {
                        Text("This browser will get into every application, not only \(request.app.name).")
                    }
                }
                Section {
                    Picker("For", selection: $duration) {
                        ForEach(LetInDuration.allCases) { duration in
                            Text(Format.title(of: duration)).tag(duration)
                        }
                    }
                    .pickerStyle(.menu)
                }
            }
            .safeAreaInset(edge: .bottom) {
                Button {
                    let (request, duration, scope) = (request, duration, scope)
                    dismiss()
                    Task { await model.approve(request, for: duration, scope: scope) }
                } label: {
                    Text("Let In").frame(maxWidth: .infinity)
                }
                .primaryButtonStyle()
                .padding()
            }
            .navigationTitle("Let in")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
        }
    }
}

private extension LetInSheet {
    /// Under "Only <app>": the host, and the id when it says more (the label is the server's; the id is what is signed).
    var scopeDetail: String? {
        let parts = [request.app.name == request.host ? nil : request.host, request.app.showsID(host: request.host) ? String(localized: "ID \(request.app.id)") : nil].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

/// A choice of the scope: its name and, beneath it, what it covers.
private struct ScopeLabel: View {
    let title: String
    let detail: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title)
            if let detail { Text(detail).font(.footnote).foregroundStyle(.secondary) }
        }
    }
}
