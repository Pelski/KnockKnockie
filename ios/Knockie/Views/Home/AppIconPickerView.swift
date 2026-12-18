import KnockieCore
import SwiftUI

extension AppIconChoice {
    var title: LocalizedStringKey {
        switch self {
        case .automatic: "Automatic"
        case .light: "Light"
        case .dark: "Dark"
        case .blue: "Blue"
        case .graphite: "Graphite"
        case .indigo: "Indigo"
        case .orange: "Orange"
        }
    }

    /// The picture of the icon in the asset catalog (the automatic one follows the appearance).
    var preview: String { "IconPreview-" + rawValue.prefix(1).uppercased() + rawValue.dropFirst() }
}

/// The choice of app icon: a list of the icons, the one in use ticked. Nothing changes until a row is tapped.
struct AppIconPickerView: View {
    let model: AppIconModel

    var body: some View {
        List {
            Section {
                ForEach(AppIconChoice.allCases) { choice in
                    Button { Task { await model.choose(choice) } } label: {
                        HStack(spacing: 16) {
                            Image(choice.preview)
                                .resizable()
                                .scaledToFit()
                                .frame(width: 60, height: 60)
                                .clipShape(.rect(cornerRadius: 13.5, style: .continuous))
                                .overlay { RoundedRectangle(cornerRadius: 13.5, style: .continuous).strokeBorder(Color(.separator), lineWidth: 0.5) }
                                .accessibilityHidden(true)
                            Text(choice.title)
                            Spacer()
                            if model.selection == choice {
                                Image(systemName: "checkmark").fontWeight(.semibold).foregroundStyle(.tint).accessibilityIdentifier("icon-selected")
                            }
                        }
                        .contentShape(.rect)
                    }
                    .foregroundStyle(.primary)
                    .accessibilityAddTraits(model.selection == choice ? .isSelected : [])
                }
            } footer: {
                if let failure = model.failure {
                    Text(failure).foregroundStyle(.red)
                } else {
                    Text("Automatic follows the appearance of the system: the light icon in light mode, the dark one in dark mode.")
                }
            }
        }
        .navigationTitle("App Icon")
        .navigationBarTitleDisplayMode(.inline)
    }
}
