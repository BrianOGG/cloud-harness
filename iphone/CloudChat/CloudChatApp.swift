import SwiftUI

@main
struct CloudChatApp: App {
    @State private var connection: Connection?
    @State private var restored = false
    @State private var failure: String?

    var body: some Scene {
        WindowGroup {
            Group {
                if let connection {
                    ChatScreen(api: CloudAPI(connection: connection)) {
                        self.connection = nil
                    }
                } else if restored {
                    ConnectView(error: failure) { connection = $0 }
                } else {
                    ProgressView()
                }
            }
            .tint(.primary)
            .task {
                guard !restored else { return }
                do { connection = try Connection.load() }
                catch { failure = error.localizedDescription }
                restored = true
            }
        }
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
    @State private var address = ""
    @State private var token = ""
    @State private var busy = false
    @State var error: String?
    let connected: (Connection) -> Void

    var body: some View {
        GeometryReader { proxy in
            ScrollView {
                VStack(spacing: 24) {
                    VStack(spacing: 12) {
                        HarnessMark(size: 64)
                        Text("Cloud Harness").font(.largeTitle.bold())
                        Text("连接你的云端工作区").foregroundStyle(.secondary)
                    }
                    .padding(.bottom, 14)

                    VStack(spacing: 12) {
                        TextField("服务地址", text: $address, prompt: Text(verbatim: "https://harness.example.com"))
                            .accessibilityLabel("服务地址")
                            .keyboardType(.URL)
                            .textContentType(.URL)
                            .modifier(InputStyle())
                        SecureField("HTTP 令牌", text: $token)
                            .modifier(InputStyle())
                    }
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .disabled(busy)

                    if let error {
                        Text(error).font(.callout).foregroundStyle(.red)
                    }

                    Button {
                        Task { await connect() }
                    } label: {
                        HStack {
                            if busy { ProgressView().tint(Color(uiColor: .systemBackground)) }
                            Text(busy ? "正在连接…" : "连接").fontWeight(.semibold)
                        }
                        .frame(maxWidth: .infinity, minHeight: 54)
                        .foregroundStyle(Color(uiColor: .systemBackground))
                        .background(Color.primary, in: Capsule())
                    }
                    .opacity(address.isEmpty || token.isEmpty ? 0.5 : 1)
                    .disabled(busy || address.isEmpty || token.isEmpty)
                    Text("令牌保存在本机钥匙串中。")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                .padding(28)
                .frame(maxWidth: 480)
                .frame(maxWidth: .infinity, minHeight: proxy.size.height)
            }
            .scrollDismissesKeyboard(.interactively)
        }
    }

    private func connect() async {
        busy = true
        error = nil
        defer { busy = false }
        do {
            let config = try Connection(address: address, token: token)
            let _: [Conversation] = try await CloudAPI(connection: config).get("sessions")
            try config.save()
            connected(config)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private struct InputStyle: ViewModifier {
        func body(content: Content) -> some View {
            content
                .padding(.horizontal, 18)
                .frame(minHeight: 54)
                .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 16))
        }
    }
}
