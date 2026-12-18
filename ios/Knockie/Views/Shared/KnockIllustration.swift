import SwiftUI

/// The product's motif drawn as vector shapes: a door ajar, two eyes peeking out of the dark doorway, a soft shadow on the floor and a quiet shape behind.
/// The door, frame, doorway and eyes use the brand colours (`Brand`), the same in light and dark; the quiet shape behind follows the accent. Alive when `isAnimated`: the
/// eyes blink every few seconds and glance sideways now and then, and the door breathes a few degrees. It stands still under Reduce Motion. Decorative: the text
/// next to it carries the meaning.
struct KnockIllustration: View {
    var size: CGFloat
    var isAnimated = true
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Group {
            if isAnimated && !reduceMotion {
                TimelineView(.animation(minimumInterval: 1.0 / 30.0)) { context in
                    IllustrationCanvas(pose: .at(context.date.timeIntervalSinceReferenceDate))
                }
            } else {
                IllustrationCanvas(pose: .still)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// Where the moving parts are at one moment.
/// The colours of the logo, identical in light and dark.
enum Brand {
    static let frame = Color(red: 0x0A / 255, green: 0x7A / 255, blue: 0xFF / 255)
    static let doorStart = Color(red: 0x00, green: 0x62 / 255, blue: 0xE0 / 255)
    static let doorEnd = Color(red: 0x3D / 255, green: 0x9B / 255, blue: 0xFF / 255)
    static let doorway = Color(red: 0x07 / 255, green: 0x0B / 255, blue: 0x18 / 255)
    static let eyes = Color(red: 1, green: 0xF4 / 255, blue: 0xDC / 255)
}

struct IllustrationPose: Equatable {
    /// How far the door is open beyond its resting angle, in drawing units (negative: closing a little)
    var door: CGFloat
    /// 1 when the eyes are open, near 0 in the middle of a blink
    var eyesOpen: CGFloat
    /// How far the eyes look to the side, in drawing units
    var glance: CGFloat

    static let still = IllustrationPose(door: 0, eyesOpen: 1, glance: 0)

    /// The pose `time` seconds into the cycle: a breath every 5.5 s, a blink every 4.4 s, a glance every 9 s (alternating left and right).
    static func at(_ time: TimeInterval) -> IllustrationPose {
        let breath = 0.012 * sin(time * 2 * .pi / 5.5)
        let blinkPhase = time.truncatingRemainder(dividingBy: 4.4)
        let blinkLength = 0.17
        let open = blinkPhase < blinkLength ? 1 - 0.92 * sin(.pi * blinkPhase / blinkLength) : 1
        let glancePeriod = 9.0
        let glancePhase = time.truncatingRemainder(dividingBy: glancePeriod)
        let direction: Double = Int(time / glancePeriod) % 2 == 0 ? 1 : -1
        return IllustrationPose(door: breath, eyesOpen: open, glance: 0.016 * direction * trapezoid(glancePhase, start: 3.0, rise: 0.45, hold: 0.9, fall: 0.45))
    }

    /// 0 before `start`, a smooth rise to 1 over `rise`, 1 for `hold`, a smooth fall to 0 over `fall`.
    private static func trapezoid(_ t: Double, start: Double, rise: Double, hold: Double, fall: Double) -> Double {
        func smooth(_ x: Double) -> Double { x * x * (3 - 2 * x) }
        let x = t - start
        if x <= 0 { return 0 }
        if x < rise { return smooth(x / rise) }
        if x < rise + hold { return 1 }
        if x < rise + hold + fall { return smooth(1 - (x - rise - hold) / fall) }
        return 0
    }
}

private struct IllustrationCanvas: View {
    let pose: IllustrationPose

    var body: some View {
        Canvas { context, canvas in
            let s = min(canvas.width, canvas.height)
            let accent = Color.accentColor
            func point(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: x * s, y: y * s) }
            func rect(_ x0: CGFloat, _ y0: CGFloat, _ x1: CGFloat, _ y1: CGFloat) -> CGRect { CGRect(x: x0 * s, y: y0 * s, width: (x1 - x0) * s, height: (y1 - y0) * s) }

            // The quiet shape behind.
            let backdrop = Path(ellipseIn: rect(0.04, 0.06, 0.96, 0.96))
            context.fill(backdrop, with: .radialGradient(Gradient(colors: [accent.opacity(0.20), accent.opacity(0.05)]), center: point(0.5, 0.45), startRadius: 0, endRadius: 0.5 * s))

            // The shadow on the floor.
            context.drawLayer { layer in
                layer.addFilter(.blur(radius: 0.014 * s))
                layer.fill(Path(ellipseIn: rect(0.18, 0.885, 0.84, 0.955)), with: .color(Color(.label).opacity(0.16)))
            }

            // The door frame, with the dark doorway in it.
            let frame = Path(roundedRect: rect(0.49, 0.147, 0.785, 0.815), cornerRadius: 0.045 * s, style: .continuous)
            context.fill(frame, with: .color(Brand.frame))
            let doorwayRect = rect(0.49, 0.205, 0.73, 0.757)
            let doorway = Path(roundedRect: doorwayRect, cornerRadius: 0.02 * s, style: .continuous)
            context.fill(doorway, with: .color(Brand.doorway))

            // The eyes, clipped to the doorway.
            context.drawLayer { layer in
                layer.clip(to: doorway)
                let centres: [CGFloat] = [0.576, 0.664]
                for centre in centres {
                    let width = 0.044 * s
                    let height = max(0.084 * pose.eyesOpen, 0.012) * s
                    let x = (centre + pose.glance) * s
                    let y = 0.436 * s
                    let eye = Path(roundedRect: CGRect(x: x - width / 2, y: y - height / 2, width: width, height: height), cornerRadius: width / 2, style: .continuous)
                    layer.drawLayer { glow in
                        glow.addFilter(.blur(radius: 0.012 * s))
                        glow.fill(eye, with: .color(Brand.eyes.opacity(0.35)))
                    }
                    layer.fill(eye, with: .color(Brand.eyes))
                }
            }

            // The door leaf, hinged beside the frame, breathing a little.
            let d = pose.door
            let leaf = roundedPolygon([point(0.215 + d, 0.175 + d), point(0.522, 0.08), point(0.522, 0.91), point(0.215 + d, 0.80 - d)], radius: 0.05 * s)
            context.drawLayer { layer in
                layer.addFilter(.blur(radius: 0.012 * s))
                layer.translateBy(x: 0.016 * s, y: 0.006 * s)
                layer.fill(leaf, with: .color(.black.opacity(0.28)))
            }
            context.fill(leaf, with: .linearGradient(Gradient(colors: [Brand.doorStart, Brand.doorEnd]), startPoint: point(0.215, 0.5), endPoint: point(0.522, 0.5)))
            // A light edge where the leaf meets the frame.
            var edge = Path()
            edge.move(to: point(0.512, 0.12))
            edge.addLine(to: point(0.512, 0.87))
            context.stroke(edge, with: .color(.white.opacity(0.22)), style: StrokeStyle(lineWidth: 0.006 * s, lineCap: .round))
        }
    }

    /// A polygon whose corners are rounded with `radius`.
    private func roundedPolygon(_ points: [CGPoint], radius: CGFloat) -> Path {
        var path = Path()
        guard points.count > 2 else { return path }
        let first = CGPoint(x: (points[0].x + points[1].x) / 2, y: (points[0].y + points[1].y) / 2)
        path.move(to: first)
        for index in 1...points.count {
            let corner = points[index % points.count]
            let next = points[(index + 1) % points.count]
            path.addArc(tangent1End: corner, tangent2End: next, radius: radius)
        }
        path.closeSubpath()
        return path
    }
}

/// The empty state of the home screen and its smaller cousins: the illustration, a title, a line, and facts that make it feel alive.
struct EmptyStateView<Facts: View>: View {
    let title: LocalizedStringKey
    let message: LocalizedStringKey
    var illustrationSize: CGFloat
    var isAnimated = true
    /// Keeps the message's space without showing or announcing it.
    var showsMessage = true
    @ViewBuilder var facts: Facts

    var body: some View {
        VStack(spacing: 8) {
            KnockIllustration(size: illustrationSize, isAnimated: isAnimated)
            Text(title).font(.title2.bold()).multilineTextAlignment(.center).padding(.top, 8)
            Text(message).font(.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                .opacity(showsMessage ? 1 : 0)
                .accessibilityHidden(!showsMessage)
            facts
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
        .accessibilityElement(children: .combine)
    }
}
