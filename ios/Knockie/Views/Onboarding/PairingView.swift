import KnockieCore
import SwiftUI
import UIKit

/// Pairing, in the layout of the onboarding: the scanner is the one primary action. Typing the server and code is a quieter route on its own pushed screen.
struct PairingView: View {
    let app: AppModel
    /// Set when the screen is a sheet over an existing server
    var onCancel: (() -> Void)?
    var onPaired: () -> Void = {}

    @State private var isScanning = false
    @State private var isTyping = false
    @State private var scanHint: String?
    /// A code or link that came from outside (the camera): shown to the person in the pairing drawer before anything is sent
    @State private var proposed: PairingProposal?

    var body: some View {
        NavigationStack {
            StepScaffold(buttonTitle: "Scan Code", action: { scanHint = nil; isScanning = true }) {
                StepPage(title: "Pair with your server",
                         text: "In your console, open Devices and choose Pair a phone. Then scan the QR code it shows.",
                         illustration: { side in KnockMark(size: side) }) {
                    status
                }
            } indicator: {
                Color.clear
            }
            .toolbar {
                if let onCancel { ToolbarItem(placement: .cancellationAction) { Button("Cancel", action: onCancel) } }
                ToolbarItem(placement: .topBarTrailing) { Button("Enter Code") { isTyping = true } }
            }
            .navigationDestination(isPresented: $isTyping) {
                ManualPairingView(app: app, onPaired: onPaired)
            }
            .fullScreenCover(isPresented: $isScanning) {
                ScannerScreen { text in
                    isScanning = false
                    guard let invite = PairingInvite(scanned: text) else {
                        scanHint = String(localized: "That code is not a Knockie pairing code.")
                        return
                    }
                    proposed = PairingProposal(invite: invite)
                } onCancel: {
                    isScanning = false
                }
            }
            .pairingSheet($proposed, app: app, onPaired: onPaired)
        }
        .interactiveDismissDisabled(app.isPairing)
    }

    @ViewBuilder private var status: some View {
        if let scanHint {
            Label(scanHint, systemImage: "info.circle")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
    }
}

/// Pairing by hand: the server's address and the short code, or a link from the clipboard.
struct ManualPairingView: View {
    let app: AppModel
    var onPaired: () -> Void
    @State private var address = ""
    @State private var code = ""
    @State private var proposed: PairingProposal?
    @State private var hint: String?
    @FocusState private var focus: Field?

    private enum Field { case address, code }

    private var invite: PairingInvite? { PairingInvite(address: address, typedCode: code) }

    var body: some View {
        Form {
            Section {
                TextField("Server, e.g. knock.example.com", text: $address)
                    .textContentType(.URL)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .focused($focus, equals: .address)
                    .submitLabel(.next)
                    .onSubmit { focus = .code }
                TextField("Code", text: $code)
                    .textInputAutocapitalization(.characters)
                    .autocorrectionDisabled()
                    .monospaced()
                    .focused($focus, equals: .code)
                    .submitLabel(.go)
                    .onSubmit(pairTyped)
            } footer: {
                Text("Both are shown by `knockknockie pair` and on the console's Devices page.")
            }
            Section {
                Button("Paste Link", systemImage: "doc.on.clipboard", action: pasteLink)
            }
            if let hint {
                Section { Label(hint, systemImage: "info.circle").foregroundStyle(.secondary) }
            }
        }
        .brandBackground()
        .navigationTitle("Enter Code")
        .navigationBarTitleDisplayMode(.inline)
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .bottom) {
            Button(action: pairTyped) {
                Text("Continue").frame(maxWidth: .infinity)
            }
            .primaryButtonStyle()
            .disabled(invite == nil)
            .scenePadding()
        }
        .pairingSheet($proposed, app: app, onPaired: onPaired)
    }

    private func pairTyped() {
        guard let invite else { return }
        focus = nil
        hint = nil
        proposed = PairingProposal(invite: invite, typed: address)
    }

    private func pasteLink() {
        hint = nil
        guard let text = UIPasteboard.general.string, let invite = PairingInvite(scanned: text) else {
            hint = String(localized: "The clipboard has no Knockie link.")
            return
        }
        proposed = PairingProposal(invite: invite)
    }
}
