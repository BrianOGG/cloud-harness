import SwiftUI

extension Color {
    static let cloudBlue = Color(uiColor: UIColor { traits in
        traits.userInterfaceStyle == .dark
            ? UIColor(red: 0.52, green: 0.72, blue: 1, alpha: 1)
            : UIColor(red: 0.10, green: 0.33, blue: 0.82, alpha: 1)
    })
    static let cloudSurface = Color(uiColor: .secondarySystemBackground)
    static let cloudPaper = Color(uiColor: .systemBackground)
    static let cloudHint = Color(uiColor: UIColor.label.withAlphaComponent(0.65))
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

struct ConversationStart: View {
    let compact: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let accessible = typeSize.isAccessibilitySize
        let smallMark = compact || accessible
        VStack(spacing: accessible ? 8 : 18) {
            HarnessMark(size: smallMark ? 36 : 48)
                .foregroundStyle(Color.cloudPaper)
                .background(Color.primary, in: RoundedRectangle(cornerRadius: smallMark ? 10 : 14))
            if !compact {
                Text(accessible ? "新对话" : "今天想构建什么？")
                    .font(accessible ? .headline : .title2.weight(.medium))
                    .multilineTextAlignment(.center)
                    .accessibilityAddTraits(.isHeader)
            }
        }
        .padding(.horizontal, accessible ? 16 : 24)
        .padding(.vertical, 18)
        .animation(reduceMotion ? nil : .smooth(duration: 0.26), value: compact)
    }

}

struct CloudMenu<Value: Hashable>: View {
    let title: String
    let options: [(id: Value, label: String)]
    @Binding var selection: Value
    var symbol: String?
    var showsTitle = true
    var stacksValue = false
    var detail: (Value) -> String? = { _ in nil }
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var showing = false
    @State private var search = ""
    @State private var menuHeight: CGFloat?

    private var current: String { options.first { $0.id == selection }?.label ?? "选择" }
    private var searchable: Bool { options.count > 9 }

    var body: some View {
        Button { search = ""; showing = true } label: {
            let stacked = stacksValue || typeSize.isAccessibilitySize
            let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(spacing: 12))
            layout {
                if showsTitle {
                    HStack(spacing: 12) {
                        if let symbol, !typeSize.isAccessibilitySize {
                            Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 24)
                        }
                        Text(title).layoutPriority(1)
                    }.layoutPriority(1)
                }
                HStack(spacing: 7) {
                    if showsTitle && !stacked { Spacer(minLength: 0) }
                    Text(current).fixedSize(horizontal: false, vertical: true).lineLimit(stacked ? nil : 2).truncationMode(.middle)
                        .multilineTextAlignment(stacked ? .leading : .trailing)
                    if !showsTitle || stacked { Spacer(minLength: 0) }
                    Image(systemName: "chevron.down").font(.footnote.weight(.medium))
                }.foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(options.isEmpty)
        .accessibilityLabel(title).accessibilityValue(current)
        .popover(isPresented: $showing) {
            if searchable || typeSize.isAccessibilitySize {
                NavigationStack {
                    Group {
                        if searchable {
                            list.searchable(text: $search, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索")
                        } else { list }
                    }
                    .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
                    .toolbar { ToolbarItem(placement: .cancellationAction) { Button("取消") { showing = false } } }
                }
                .presentationDetents([.large])
            } else {
                list.frame(idealWidth: 300, idealHeight: menuHeight ?? CGFloat(options.count * 48 + 16))
                    .presentationBackground(Color(uiColor: .secondarySystemGroupedBackground))
                    .presentationCompactAdaptation(.popover)
            }
        }
    }

    private var list: some View {
        let matches = options.filter {
            search.isEmpty || $0.label.localizedStandardContains(search) || detail($0.id)?.localizedStandardContains(search) == true
        }
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(matches, id: \.id) { item in
                        let chosen = item.id == selection
                        Button {
                            showing = false
                            if !chosen { selection = item.id }
                        } label: {
                            HStack(spacing: 10) {
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(item.label).fontWeight(chosen ? .medium : .regular)
                                    if let subtitle = detail(item.id), !subtitle.isEmpty {
                                        Text(subtitle).font(.footnote).foregroundStyle(.secondary)
                                    }
                                }.multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                                Spacer(minLength: 0)
                                if chosen { Image(systemName: "checkmark").font(.subheadline.weight(.semibold)) }
                            }
                            .padding(.vertical, 6).padding(.horizontal, 12)
                            .frame(minHeight: 48).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain).accessibilityAddTraits(chosen ? .isSelected : [])
                        .id(item.id)
                    }
                    if matches.isEmpty { Text("无匹配项").foregroundStyle(.secondary).padding() }
                }
                .padding(8)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
                    if !searchable { menuHeight = height.rounded(.up) }
                }
            }
            .scrollIndicatorsFlash(onAppear: true)
            .scrollBounceBehavior(.basedOnSize)
            .onAppear { proxy.scrollTo(selection, anchor: .center) }
        }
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
            CloudMenu(title: title, options: options.map { ($0, label($0)) }, selection: $selection, showsTitle: false)
                .padding(.horizontal, 12)
                .background(Color.primary.opacity(0.055), in: RoundedRectangle(cornerRadius: 12))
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
            Button(action: retry) {
                Label("重试", systemImage: "arrow.clockwise")
                    .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
                    .frame(minHeight: 44)
            }
                .font(.subheadline.weight(.medium)).foregroundStyle(Color.cloudBlue)
                .buttonStyle(.borderless)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
