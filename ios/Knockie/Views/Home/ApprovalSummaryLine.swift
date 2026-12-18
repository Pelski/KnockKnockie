import KnockieCore
import SwiftUI

/// What a plain "Let In" is about to do, written where the button is: how long and how far ("1 hour · Only Grafana"). When it reaches everything behind the gate the
/// line is a warning, not a detail: a triangle, the word in full weight and what it means beneath, so nobody lets a browser into everything without having seen it.
struct ApprovalSummaryLine: View {
    enum Style {
        /// The row for choosing the duration and scope
        case options
        /// In a compact row, led by what it is about
        case row
    }

    let defaults: ApprovalDefaults
    let app: AppRef
    let style: Style

    var body: some View {
        let summary = Format.summary(of: defaults, app: app)
        let line = style == .row ? String(localized: "Let In: \(summary)") : summary
        VStack(alignment: .leading, spacing: 2) {
            if defaults.scope == .all {
                Label {
                    Text(line).fontWeight(.semibold).foregroundStyle(.primary)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
                Text("Every application behind this gate").foregroundStyle(.secondary)
            } else if style == .options {
                ViewThatFits(in: .horizontal) {
                    Text(line).fixedSize()
                    VStack(alignment: .leading, spacing: 2) {
                        Text(Format.title(of: defaults.duration))
                        Text(app.name).foregroundStyle(.secondary)
                    }
                }
            } else {
                Text(line).foregroundStyle(.secondary)
            }
        }
        .font(style == .row ? .footnote : .subheadline.weight(.medium))
        .multilineTextAlignment(.leading)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
