import KnockieCore
import SwiftUI

/// The code as dots, as the gate's page draws it: per digit a 3x3 square of small circles with as many lit as the digit.
struct CodeDotsView: View {
    let code: String
    let requestID: String
    var dot: CGFloat = 7

    var body: some View {
        let digits = CodeDots.lit(code: code, requestID: requestID)
        HStack(spacing: dot * 2.2) {
            ForEach(digits.indices, id: \.self) { index in
                Grid(horizontalSpacing: dot * 0.6, verticalSpacing: dot * 0.6) {
                    ForEach(0..<3, id: \.self) { row in
                        GridRow {
                            ForEach(0..<3, id: \.self) { column in
                                Circle()
                                    .fill(digits[index].contains(row * 3 + column) ? Color.accentColor : Color(.tertiarySystemFill))
                                    .frame(width: dot, height: dot)
                            }
                        }
                    }
                }
            }
        }
        .accessibilityHidden(true)
    }
}
