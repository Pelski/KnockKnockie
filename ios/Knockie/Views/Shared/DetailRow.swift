import SwiftUI

/// One labelled fact in a detail view. Long press copies it, and the value can be selected.
struct DetailRow: View {
    let title: LocalizedStringKey
    let value: String
    var isMonospaced = false

    init(_ title: LocalizedStringKey, _ value: String, isMonospaced: Bool = false) {
        self.title = title
        self.value = value
        self.isMonospaced = isMonospaced
    }

    var body: some View {
        LabeledContent {
            Text(value)
                .font(isMonospaced ? .body.monospaced() : .body)
                .multilineTextAlignment(.trailing)
                .textSelection(.enabled)
        } label: {
            Text(title)
        }
        .contextMenu {
            Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = value }
        }
        .accessibilityElement(children: .combine)
    }
}
