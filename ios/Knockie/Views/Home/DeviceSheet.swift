import KnockieCore
import SwiftUI

/// This phone's registration on one server: the key's fingerprint, the server, whether this phone may decide, and unpairing.
struct DeviceSheet: View {
    let app: AppModel
    let model: ServerModel
    var onPairAnother: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var isConfirmingUnpair = false
    @State private var isConfirmingLocalRemoval = false
    @State private var unpairFailure: KnockFailure?
    @State private var icons = AppIconModel(system: SystemIcons())
    @State private var path: [DeviceRoute] = UserDefaults.standard.bool(forKey: "KnockieIconPicker") ? [.icon] : []

    private enum DeviceRoute: Hashable { case icon }

    var body: some View {
        NavigationStack(path: $path) {
            List {
                Section {
                    LabeledContent("Fingerprint") {
                        Text(Place.fingerprint(model.server.keyID))
                            .font(.body.monospaced())
                            .textSelection(.enabled)
                    }
                    LabeledContent("Name", value: model.device?.name ?? model.server.deviceName)
                } header: {
                    Text("This phone")
                } footer: {
                    Text("The key is created on this phone, never leaves it, and is only used to sign what you decide.")
                }
                Section("Server") {
                    LabeledContent("Name", value: model.server.name)
                    LabeledContent("Address", value: model.server.address.display)
                    LabeledContent("Permission") {
                        Text(model.canApprove ? String(localized: "May let browsers in") : String(localized: "Can only watch"))
                            .foregroundStyle(model.canApprove ? Color.green : Color.secondary)
                    }
                    if let hosts = model.device?.passHosts, !hosts.isEmpty {
                        LabeledContent("Pass hosts", value: hosts.joined(separator: ", "))
                    }
                }
                if icons.isAvailable {
                    Section {
                        NavigationLink(value: DeviceRoute.icon) {
                            LabeledContent("App Icon") { Text(icons.selection.title) }
                        }
                    }
                }
                Section {
                    Button {
                        dismiss()
                        onPairAnother()
                    } label: {
                        Label("Pair Another Server", systemImage: "plus")
                    }
                    Button("Unpair This Phone", role: .destructive) { isConfirmingUnpair = true }
                        .confirmationDialog("Unpair from \(model.server.name)?", isPresented: $isConfirmingUnpair, titleVisibility: .visible) {
                            Button("Unpair", role: .destructive) {
                                Task {
                                    do {
                                        try await app.unpair(model, remotely: true)
                                        dismiss()
                                    } catch {
                                        unpairFailure = KnockFailure(error)
                                    }
                                }
                            }
                        } message: {
                            Text("This phone's key is deleted and the server stops sending it requests.")
                        }
                }
                if let unpairFailure {
                    Section {
                        Text(Format.message(unpairFailure)).foregroundStyle(.red)
                        Button("Remove from This Phone Only", role: .destructive) { isConfirmingLocalRemoval = true }
                            .confirmationDialog("Remove \(model.server.name) from this phone?", isPresented: $isConfirmingLocalRemoval, titleVisibility: .visible) {
                                Button("Remove from This Phone Only", role: .destructive) {
                                    Task { try? await app.unpair(model, remotely: false); dismiss() }
                                }
                            } message: {
                                Text("The server is not told. It keeps this phone in its list until you remove it there.")
                            }
                    } footer: {
                        Text("The server keeps this phone in its list until you remove it there with `knockknockie devices remove`.")
                    }
                }
            }
            .navigationDestination(for: DeviceRoute.self) { _ in AppIconPickerView(model: icons) }
            .navigationTitle("This phone")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
        }
    }
}
