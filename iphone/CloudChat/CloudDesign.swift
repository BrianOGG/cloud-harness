import SwiftUI

extension Color {
    static let cloudBlue = Color(uiColor: UIColor { traits in
        traits.userInterfaceStyle == .dark
            ? UIColor(red: 0.52, green: 0.72, blue: 1, alpha: 1)
            : UIColor(red: 0.10, green: 0.33, blue: 0.82, alpha: 1)
    })
    static let cloudSurface = Color(uiColor: .secondarySystemBackground)
    static let cloudPaper = Color(uiColor: .systemBackground)
}

struct CloudPress: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .opacity(configuration.isPressed ? 0.72 : 1)
            .scaleEffect(configuration.isPressed && !reduceMotion ? 0.97 : 1)
            .animation(reduceMotion ? nil : .snappy(duration: 0.18), value: configuration.isPressed)
    }
}

// A stack of curved contours. The same shape contracts into a faster pulse during a run.
struct CloudWave: View {
    var active = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var phase
    @Environment(\.colorScheme) private var scheme
    @State private var appeared = Date()

    var body: some View {
        TimelineView(.animation(minimumInterval: 1 / 24, paused: reduceMotion || phase != .active)) { time in
            let seconds = time.date.timeIntervalSinceReferenceDate
            let angle = reduceMotion ? 0 : seconds * (active ? 2.8 : 0.62)
            // Open the contours from a single ribbon on entering a new conversation.
            let elapsed = max(0, time.date.timeIntervalSince(appeared))
            let progress = reduceMotion || active ? 1 : min(1, elapsed / 0.56)
            let spread = 1 - pow(1 - progress, 3)
            Canvas { context, size in
                let count = active ? 13 : 36
                let colors: [Color] = scheme == .dark
                    ? [.cyan, .cloudBlue, Color(red: 0.64, green: 0.55, blue: 1)]
                    : [Color(red: 0, green: 0.75, blue: 0.95), .cloudBlue, .indigo]
                let ink = GraphicsContext.Shading.linearGradient(
                    Gradient(colors: colors), startPoint: CGPoint(x: -53, y: -20), endPoint: CGPoint(x: 55, y: 22)
                )
                context.translateBy(x: size.width / 2, y: size.height / 2)
                let scale = min(size.width / 132, size.height / 98)
                context.scaleBy(x: scale, y: scale)
                context.rotate(by: .degrees(-12 + 6 * sin(angle)))
                for layer in 0...count {
                    let t = Double(layer) / Double(count) * 2 - 1
                    let radius = sqrt(1 - 0.8 * t * t)
                    var loop = Path()
                    for step in 0..<96 {
                        let theta = Double(step) * .pi / 48
                        let x = 56 * radius * cos(theta) + 4 * t
                        let wave = sin(2 * theta + t * 1.7 * spread + 0.9 * sin(angle))
                        let y = 29 * t * spread + radius * (16 * sin(theta) + 14 * wave)
                        let point = CGPoint(x: x, y: y)
                        if step == 0 { loop.move(to: point) }
                        else { loop.addLine(to: point) }
                    }
                    loop.closeSubpath()
                    context.stroke(loop, with: ink, lineWidth: active ? 3 : 0.82)
                }
            }
        }
        .accessibilityHidden(true)
        .allowsHitTesting(false)
    }
}

// Layered paper, a code lens and a route share the same tilted, two-ink drawing style.
private enum StarterArt {
    case project, review, plan

    var image: some View {
        Canvas { context, size in
            context.scaleBy(x: size.width / 48, y: size.height / 48)
            let accent: Color = self == .plan ? .indigo : self == .review ? .teal : .cloudBlue
            let wash = GraphicsContext.Shading.linearGradient(
                Gradient(colors: [accent.opacity(0.06), accent.opacity(0.36)]),
                startPoint: CGPoint(x: 8, y: 4), endPoint: CGPoint(x: 36, y: 42)
            )
            let ink = GraphicsContext.Shading.color(accent)
            let stroke = StrokeStyle(lineWidth: 2.1, lineCap: .round, lineJoin: .round)
            switch self {
            case .project:
                for y in [28, 21, 14] {
                    let level = CGFloat(y)
                    var layer = Path()
                    layer.move(to: CGPoint(x: 5, y: level))
                    layer.addLine(to: CGPoint(x: 24, y: level + 9))
                    layer.addLine(to: CGPoint(x: 43, y: level))
                    layer.addLine(to: CGPoint(x: 24, y: level - 9))
                    layer.closeSubpath()
                    context.fill(layer, with: .color(.cloudPaper))
                    context.fill(layer, with: wash)
                    context.stroke(layer, with: ink, style: stroke)
                }
            case .review:
                let lens = Path(ellipseIn: CGRect(x: 6, y: 5, width: 30, height: 30))
                context.fill(lens, with: wash)
                context.stroke(lens, with: ink, style: stroke)
                var detail = Path()
                detail.move(to: CGPoint(x: 32, y: 31))
                detail.addLine(to: CGPoint(x: 41, y: 40))
                for direction: CGFloat in [-1, 1] {
                    detail.move(to: CGPoint(x: 21 + 3 * direction, y: 16))
                    detail.addLine(to: CGPoint(x: 21 + 7 * direction, y: 20))
                    detail.addLine(to: CGPoint(x: 21 + 3 * direction, y: 24))
                }
                context.stroke(detail, with: ink, style: stroke)
            case .plan:
                var route = Path()
                route.move(to: CGPoint(x: 10, y: 37))
                route.addLine(to: CGPoint(x: 33, y: 37))
                route.addCurve(to: CGPoint(x: 33, y: 24), control1: CGPoint(x: 42, y: 37), control2: CGPoint(x: 42, y: 24))
                route.addLine(to: CGPoint(x: 14, y: 24))
                route.addCurve(to: CGPoint(x: 14, y: 11), control1: CGPoint(x: 5, y: 24), control2: CGPoint(x: 5, y: 11))
                route.addLine(to: CGPoint(x: 35, y: 11))
                context.stroke(route, with: ink, style: stroke)
                for point in [CGPoint(x: 10, y: 37), CGPoint(x: 23, y: 24), CGPoint(x: 35, y: 11)] {
                    let node = Path(ellipseIn: CGRect(x: point.x - 4.5, y: point.y - 4.5, width: 9, height: 9))
                    context.fill(node, with: .color(.cloudPaper))
                    context.fill(node, with: wash)
                    context.stroke(node, with: ink, style: stroke)
                }
            }
        }
        .frame(width: 42, height: 42)
        .accessibilityHidden(true)
    }
}

struct ConversationStart: View {
    let compact: Bool
    let suggest: (String) -> Void
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var stacked: Bool { typeSize >= .xxLarge }

    var body: some View {
        let accessible = typeSize.isAccessibilitySize
        let smallMark = compact || accessible
        VStack(spacing: accessible ? 8 : 18) {
            CloudWave().frame(width: smallMark ? 90 : 170, height: smallMark ? 64 : 132)
                .background {
                    RadialGradient(colors: [.cloudBlue.opacity(0.11), .clear], center: .center,
                                   startRadius: 0, endRadius: smallMark ? 70 : 150)
                        .frame(width: 300, height: 300)
                }
            if !compact {
                Text(accessible ? "新对话" : "今天想做点什么？")
                    .font(accessible ? .headline : .title.bold())
                    .multilineTextAlignment(.center)
                    .accessibilityAddTraits(.isHeader)
                let layout = stacked ? AnyLayout(VStackLayout(spacing: 8)) : AnyLayout(HStackLayout(spacing: 10))
                layout {
                    suggestion("项目结构", art: .project,
                               prompt: "梳理当前项目的目录结构，说明核心模块和入口。")
                    suggestion("审查改动", art: .review,
                               prompt: "审查最近的代码改动，列出潜在问题和对应的测试建议。")
                    suggestion("制定计划", art: .plan,
                               prompt: "先帮我制定一份分步实现计划，需求是：")
                }
                .frame(maxWidth: accessible ? .infinity : 358)
                .padding(.top, accessible ? 0 : 20)
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: 8)))
            }
        }
        .padding(.horizontal, accessible ? 16 : 24)
        .padding(.vertical, 18)
        .animation(reduceMotion ? nil : .smooth(duration: 0.26), value: compact)
    }

    private func suggestion(_ title: String, art: StarterArt, prompt: String) -> some View {
        Button { suggest(prompt) } label: {
            let layout = stacked ? AnyLayout(HStackLayout(spacing: 14)) : AnyLayout(VStackLayout(spacing: 10))
            layout {
                art.image
                Text(title).font(stacked ? .body : .subheadline.weight(.medium))
                if stacked { Spacer(minLength: 0) }
            }
            .padding(.horizontal, stacked ? 14 : 2)
            .padding(.vertical, stacked ? 8 : 14)
            .frame(maxWidth: .infinity, minHeight: 52)
            .background(Color.cloudSurface.opacity(0.68), in: RoundedRectangle(cornerRadius: 22))
            .contentShape(RoundedRectangle(cornerRadius: 22))
        }
        .accessibilityHint("填入输入框，可编辑后发送")
        .buttonStyle(CloudPress())
    }
}

struct CloudChoices<Value: Hashable>: View {
    let title: String
    let options: [Value]
    @Binding var selection: Value
    let label: (Value) -> String
    @Namespace private var highlight
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 0) {
                ForEach(options, id: \.self) { option in
                    let selected = selection == option
                    Button {
                        selection = option
                    } label: {
                        Text(label(option))
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(selected ? Color.cloudPaper : .secondary)
                            .fixedSize()
                            .padding(.horizontal, 10)
                            .frame(minWidth: 44, maxWidth: .infinity, minHeight: 44)
                            .background {
                                if selected {
                                    Capsule().fill(Color(uiColor: .label))
                                        .matchedGeometryEffect(id: "choice", in: highlight)
                                        .padding(.vertical, 3)
                                }
                            }
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(selected ? .isSelected : [])
                }
            }
            .padding(.horizontal, 3)
            .background(Color.primary.opacity(0.055), in: Capsule())
            .animation(reduceMotion ? nil : .snappy(duration: 0.25), value: selection)
            Menu {
                Picker(title, selection: $selection) {
                    ForEach(options, id: \.self) { Text(label($0)).tag($0) }
                }
            } label: {
                HStack {
                    Text(label(selection)).font(.body.weight(.medium))
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.footnote)
                }
                .foregroundStyle(Color.cloudBlue)
                .padding(.horizontal, 14).padding(.vertical, 8)
                .frame(minHeight: 44)
                .background(Color.cloudBlue.opacity(0.08), in: RoundedRectangle(cornerRadius: 16))
            }
            .accessibilityLabel(title)
            .accessibilityValue(label(selection))
        }
    }
}

struct CloudLoading: View {
    let title: String

    var body: some View {
        VStack(spacing: 12) {
            CloudWave(active: true).frame(width: 58, height: 44)
            Text(title).font(.subheadline).foregroundStyle(.secondary)
        }
        .multilineTextAlignment(.center)
        .padding()
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .combine)
    }
}

struct RetryNotice: View {
    let message: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label(message, systemImage: "exclamationmark.circle")
                .font(.subheadline).foregroundStyle(.secondary).textSelection(.enabled)
            Button("重新加载", systemImage: "arrow.clockwise", action: retry)
                .font(.subheadline.weight(.medium)).foregroundStyle(Color.cloudBlue)
                .frame(minHeight: 44)
                .buttonStyle(.borderless)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
