import SwiftUI

enum AppAppearance: String, CaseIterable {
    case system, light, dark

    var title: String {
        switch self {
        case .system: "跟随系统"
        case .light: "浅色"
        case .dark: "深色"
        }
    }

    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

@main
struct CloudChatApp: App {
    @AppStorage("appearance") private var appearance = AppAppearance.system
    @State private var library = HostLibrary()
    @State private var restored = false
    @State private var failure: String?

    var body: some Scene {
        // One scene serves the first window and every conversation opened beside it.
        WindowGroup(id: "chat", for: WindowTarget.self) { target in
            Group {
                if restored, let first = library.preferred {
                    HostRoot(first: library.host(target.wrappedValue?.host) ?? first, target: target.wrappedValue)
                } else if let failure {
                    RetryNotice(message: failure) { restore() }.padding()
                } else if restored {
                    ConnectView { _ = try library.add($0) }
                } else {
                    CloudLoading(title: "正在恢复连接…")
                }
            }
            .environment(library)
            .tint(.primary)
            .preferredColorScheme(appearance.scheme)
            .task {
                guard !restored else { return }
                restore()
            }
        }
    }

    private func restore() {
        do {
            try library.restore()
            failure = nil
        } catch { failure = error.localizedDescription }
        restored = true
    }
}

struct HarnessMark: View {
    let size: CGFloat

    var body: some View {
        Canvas { context, bounds in
            context.scaleBy(x: bounds.width / 32, y: bounds.height / 32)
            var arc = Path()
            arc.addArc(center: CGPoint(x: 15.7, y: 16), radius: 10,
                       startAngle: .degrees(37), endAngle: .degrees(323), clockwise: false)
            context.stroke(arc, with: .foreground, style: StrokeStyle(lineWidth: 3, lineCap: .round))
            for x in [12.7, 18.1] {
                var line = Path()
                line.move(to: CGPoint(x: x, y: 14.3))
                line.addLine(to: CGPoint(x: x, y: 16.9))
                context.stroke(line, with: .foreground, style: StrokeStyle(lineWidth: 2.8, lineCap: .round))
            }
            context.fill(Path(roundedRect: CGRect(x: 23.2, y: 13.5, width: 5, height: 5), cornerRadius: 1.5),
                         with: .foreground)
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

struct ConnectView: View {
    private enum Field { case address, token }
    @FocusState private var focus: Field?
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var address = ""
    @State private var token = ""
    @State private var busy = false
    @State private var connecting: Task<Void, Never>?
    @State var error: String?
    let connected: (Connection) throws -> Void

    private var valid: Bool {
        !address.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        !token.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        GeometryReader { proxy in
            ScrollView {
                VStack(spacing: 18) {
                    VStack(spacing: 10) {
                        if proxy.size.height > 480 && !typeSize.isAccessibilitySize {
                            CloudWave(active: busy).frame(width: 156, height: 114)
                        }
                        Text("Cloud Harness").font(typeSize.isAccessibilitySize ? .headline : .largeTitle.bold())
                            .accessibilityAddTraits(.isHeader)
                            .multilineTextAlignment(.center)
                    }
                    .padding(.bottom, 24)

                    VStack(spacing: 12) {
                        field("globe", .address) {
                            TextField("服务地址", text: $address, prompt: Text("https://…").foregroundColor(.cloudHint))
                                .accessibilityLabel("服务地址")
                                .keyboardType(.URL)
                                .textContentType(.URL)
                                .submitLabel(.next)
                                .onSubmit { focus = .token }
                        }
                        field("key", .token) {
                            SecureField("HTTP 令牌", text: $token, prompt: Text("粘贴令牌").foregroundColor(.cloudHint))
                                .textContentType(.oneTimeCode)
                                .submitLabel(.go)
                                .onSubmit { startConnecting() }
                        }
                    }
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .disabled(busy)
                    .onChange(of: address) { error = nil }
                    .onChange(of: token) { error = nil }

                    if let error {
                        Label(error, systemImage: "exclamationmark.circle")
                            .font(.callout).foregroundStyle(.red)
                    }

                    Button {
                        startConnecting()
                    } label: {
                        HStack {
                            if busy { ProgressView().tint(Color(uiColor: .systemBackground)) }
                            Text(busy ? "正在连接…" : "连接工作区").fontWeight(.semibold)
                            if !busy { Image(systemName: "arrow.right") }
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 10)
                        .frame(maxWidth: .infinity, minHeight: 54)
                        .foregroundStyle(Color(uiColor: .systemBackground))
                        .background(Color.primary, in: Capsule())
                    }
                    .buttonStyle(CloudPress())
                    .opacity(valid ? 1 : 0.52)
                    .animation(.easeOut(duration: 0.18), value: valid)
                    .disabled(busy || !valid)
                    Label("令牌保存在本机钥匙串中", systemImage: "lock")
                        .font(.footnote).foregroundStyle(Color.cloudHint)
                }
                .padding(typeSize.isAccessibilitySize ? 16 : 28)
                .frame(maxWidth: 480)
                .frame(maxWidth: .infinity, minHeight: proxy.size.height)
            }
            .scrollDismissesKeyboard(.interactively)
            .interactiveDismissDisabled(busy)
            .onDisappear { connecting?.cancel() }
        }
    }

    private func startConnecting() {
        guard !busy else { return }
        connecting = Task { await connect() }
    }

    private func connect() async {
        guard !busy, valid else { return }
        focus = nil
        busy = true
        error = nil
        defer { busy = false }
        do {
            let config = try Connection(address: address, token: token)
            let _: [Conversation] = try await CloudAPI(connection: config).get("sessions")
            try Task.checkCancellation()
            try connected(config)
            token = ""
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func field(_ icon: String, _ id: Field, @ViewBuilder input: () -> some View) -> some View {
        let focused = focus == id
        return HStack(spacing: 12) {
            Image(systemName: icon).dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .frame(width: 22).foregroundStyle(focused ? Color.cloudBlue : .secondary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(id == .address ? "HTTPS 服务地址" : "HTTP 令牌")
                    .font(.footnote.weight(.medium)).accessibilityHidden(true)
                input().focused($focus, equals: id).tint(.cloudBlue)
            }
            if focused && !(id == .address ? address : token).isEmpty {
                Button {
                    if id == .address { address = "" } else { token = "" }
                } label: {
                    Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .accessibilityLabel(id == .address ? "清空地址" : "清空令牌")
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .frame(minHeight: 56)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
        .overlay { RoundedRectangle(cornerRadius: 18).stroke(focused ? Color.cloudBlue : .clear) }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.17), value: focused)
        .contentShape(Rectangle())
        .onTapGesture { focus = id }
    }
}
