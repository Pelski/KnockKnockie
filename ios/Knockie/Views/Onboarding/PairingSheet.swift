import KnockieCore
import SwiftUI

/// A pairing someone proposes: a scanned code, a pasted or opened link, or the server and code typed by hand (`typed` is what they wrote).
struct PairingProposal: Identifiable, Equatable {
    let id = UUID()
    let invite: PairingInvite
    var typed: String?
}

/// The whole of a pairing in one drawer rising from the bottom: the question with the server's address to check, then progress, then the confirmation with the
/// fingerprint to compare, or the reason it failed with a way to try again. It is the same sheet throughout; nothing closes and opens again.
struct PairingSheet: View {
    let proposal: PairingProposal
    let app: AppModel
    /// Called once the person has seen the confirmation and the sheet goes away.
    var onPaired: () -> Void = {}
    @State private var hasStarted = false
    @Environment(\.dismiss) private var dismiss

    private enum Phase { case asking, working, failed(PairingFailure), paired(PairedServer) }

    private var phase: Phase {
        if let server = app.lastPaired { return .paired(server) }
        if app.isPairing { return .working }
        if hasStarted, let failure = app.pairingFailure { return .failed(failure) }
        return .asking
    }

    private var address: String { proposal.invite.address.display }

    var body: some View {
        NavigationStack {
            Form {
                Section { header.frame(maxWidth: .infinity).listRowBackground(Color.clear).listRowInsets(EdgeInsets()) }
                switch phase {
                case .asking: asking
                case .working: working
                case .failed(let failure): failed(failure)
                case .paired(let server): paired(server)
                }
            }
            .listSectionSpacing(.compact)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { cancelItem }
            .safeAreaInset(edge: .bottom) {
                Button(action: primaryAction) {
                    Text(primaryTitle).frame(maxWidth: .infinity).contentTransition(.opacity)
                }
                .primaryButtonStyle()
                .disabled(isWorking)
                .scenePadding()
            }
            .animation(.smooth, value: phaseKey)
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .presentationBackground(Color(.systemGroupedBackground))
        .interactiveDismissDisabled(isWorking)
        #if DEBUG
        .task {
            // Demo scenarios that show the sheet already working or failed.
            if UserDefaults.standard.bool(forKey: "KnockiePairStart"), !hasStarted {
                hasStarted = true
                await app.pair(proposal.invite)
            }
        }
        #endif
        .onDisappear {
            // Swiping the confirmation away is acknowledging it, too.
            if app.lastPaired != nil {
                app.acknowledgePairing()
                onPaired()
            }
            app.clearPairingFailure()
        }
    }

    // MARK: States

    private var header: some View {
        VStack(spacing: 8) {
            if case .paired = phase {
                Image(systemName: "checkmark.seal.fill")
                    .resizable()
                    .scaledToFit()
                    .frame(height: 44)
                    .foregroundStyle(.green)
                    .accessibilityHidden(true)
            } else {
                KnockMark(size: 44)
            }
            Text(title)
                .font(.title3)
                .bold()
                .multilineTextAlignment(.center)
                .accessibilityAddTraits(.isHeader)
        }
    }

    private var title: LocalizedStringKey {
        switch phase {
        case .asking, .working: "Pair with \(address)?"
        case .failed: "Pairing did not work"
        case .paired(let server): "Paired with \(server.name.isEmpty ? server.address.display : server.name)"
        }
    }

    @ViewBuilder private var asking: some View {
        Section {
            LabeledContent("Server") { Text(address).monospacedDigit().textSelection(.enabled) }
            ForEach(proposal.invite.warnings(typed: proposal.typed), id: \.self) { warning in
                Label(Self.message(warning), systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange)
            }
        } footer: {
            Text("This phone gets its own key on this server. Only pair with a server you run or trust.")
        }
    }

    @ViewBuilder private var working: some View {
        Section {
            HStack(spacing: 12) {
                ProgressView()
                Text("Pairing…")
            }
        }
    }

    @ViewBuilder private func failed(_ failure: PairingFailure) -> some View {
        Section {
            Label(Format.message(failure), systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red)
            LabeledContent("Server") { Text(address).monospacedDigit() }
        }
    }

    @ViewBuilder private func paired(_ server: PairedServer) -> some View {
        Section {
            LabeledContent("Server", value: server.name.isEmpty ? server.address.display : server.name)
            LabeledContent("Address") { Text(server.address.display).monospacedDigit() }
            LabeledContent("Fingerprint") { Text(Place.fingerprint(server.keyID)).monospaced().textSelection(.enabled) }
        } footer: {
            Text("Compare the fingerprint with your console's Devices page. If it differs, remove the phone there and pair again.")
        }
    }

    /// "Cancel" stays in the bar, invisible, when it cannot be used, so the bar (and the page under it) does not change height between states.
    @ToolbarContentBuilder private var cancelItem: some ToolbarContent {
        if #available(iOS 26.0, *) {
            ToolbarItem(placement: .cancellationAction) { cancelButton }
                .sharedBackgroundVisibility(canCancel ? .automatic : .hidden)
        } else {
            ToolbarItem(placement: .cancellationAction) { cancelButton }
        }
    }

    private var cancelButton: some View {
        Button("Cancel") { dismiss() }
            .opacity(canCancel ? 1 : 0)
            .disabled(!canCancel)
            .accessibilityHidden(!canCancel)
    }

    // MARK: Actions

    private var isWorking: Bool { if case .working = phase { true } else { false } }

    private var canCancel: Bool {
        switch phase {
        case .asking, .failed: true
        case .working, .paired: false
        }
    }

    private var primaryTitle: LocalizedStringKey {
        switch phase {
        case .asking, .working: "Pair"
        case .failed: "Try Again"
        case .paired: "Done"
        }
    }

    /// Changes whenever the sheet changes what it shows, so the change is animated.
    private var phaseKey: Int {
        switch phase {
        case .asking: 0
        case .working: 1
        case .failed: 2
        case .paired: 3
        }
    }

    private func primaryAction() {
        switch phase {
        case .asking, .failed:
            hasStarted = true
            Task { await app.pair(proposal.invite) }
        case .paired:
            dismiss()
        case .working:
            break
        }
    }

    private static func message(_ warning: PairingWarning) -> LocalizedStringKey {
        switch warning {
        case .notEncrypted: "This address is not encrypted (http, not https)."
        case .differsFromTyped(let typed): "This is not the server you typed: \(typed)"
        }
    }
}

extension View {
    /// Presents the pairing drawer for a proposal that came from outside the app or from the typed form. Nothing is sent before the person answers.
    func pairingSheet(_ proposal: Binding<PairingProposal?>, app: AppModel, onPaired: @escaping () -> Void = {}) -> some View {
        sheet(item: proposal) { proposal in
            PairingSheet(proposal: proposal, app: app, onPaired: onPaired)
        }
    }
}
