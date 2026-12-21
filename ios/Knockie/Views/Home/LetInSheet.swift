import KnockieCore
import SwiftUI

/// The options of "Let In": how far this approval goes (only this application, or everything behind the gate) and for how long. A plain "Let In" does not come here,
/// it answers at once with the server's saved defaults; this sheet is for the approval that should be different, and starts from those defaults so the person sees
/// what they are changing. The application, host and code stay in front of the person while they choose, because that is what the decision is signed over.
/// The choice is one-off unless "Remember for this server" is switched on (it never starts on), and even then it is saved only once the approval went through:
/// cancelling, a failed confirmation or a refused decision save nothing.
struct LetInSheet: View {
    let request: KnockRequest
    let model: ServerModel
    @State private var scope: ApprovalScope
    @State private var duration: LetInDuration
    @State private var bindAddress: Bool
    @State private var remember = false
    @Environment(\.dismiss) private var dismiss

    init(request: KnockRequest, model: ServerModel) {
        self.request = request
        self.model = model
        _scope = State(initialValue: model.approvalDefaults.scope)
        _duration = State(initialValue: model.approvalDefaults.duration)
        _bindAddress = State(initialValue: model.approvalDefaults.bindAddress)
    }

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
                if model.canBindAddress {
                    Section {
                        Toggle(isOn: addressIsRequired ? .constant(true) : $bindAddress) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Only from this address")
                                if let ip = request.ip, !ip.isEmpty { Text(verbatim: ip).font(.footnote.monospaced()).foregroundStyle(.secondary) }
                            }
                        }
                        .disabled(addressIsRequired)
                    } footer: {
                        if addressIsRequired { Text("Required by your server") }
                    }
                }
                Section {
                    Toggle("Remember for this server", isOn: $remember)
                } footer: {
                    Text(rememberFooter)
                }
            }
            .safeAreaInset(edge: .bottom) {
                Button {
                    let (request, duration, scope, bindAddress, remember) = (request, duration, scope, bindAddress, remember)
                    dismiss()
                    Task { await model.approve(request, for: duration, scope: scope, bindAddress: bindAddress, remember: remember) }
                } label: {
                    Text("Let In").frame(maxWidth: .infinity)
                }
                .primaryButtonStyle()
                .padding()
            }
            .navigationTitle("Let In Options")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
        }
    }
}

private extension LetInSheet {
    /// The server binds every session to the address itself: the choice is made, and shown as such.
    var addressIsRequired: Bool { model.sessionBind == .address }

    /// What the switch does, said before it is used: what stays when it is off, what becomes of "Let In" when it is on (with the warning when that is everything).
    var rememberFooter: String {
        if !remember { return String(localized: "Only this time. Let In keeps using \(Format.summary(of: model.approvalDefaults, app: nil)).") }
        if scope == .all { return String(localized: "From now on, Let In lets browsers into every application behind this gate. Duration: \(Format.title(of: duration)).") }
        return String(localized: "From now on, Let In uses \(Format.summary(of: ApprovalDefaults(duration: duration, scope: scope, bindAddress: bindAddress), app: nil)) for this server.")
    }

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
