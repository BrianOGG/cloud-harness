import SwiftUI

/// The session's cloud browser: live frames, navigation and a short control lease for taking over from the agent.
@MainActor @Observable
final class BrowserLink {
    struct Status: Decodable {
        struct Control: Decodable { let owner: String; let controlToken: String? }
        let available, active, ready: Bool
        let starting: Bool?
        let url, title, error: String?
        let control: Control
    }

    private(set) var status: Status?
    private(set) var frame: UIImage?
    private(set) var viewport = CGSize.zero
    private(set) var token: String? {
        didSet { if token != oldValue { queue.removeAll() } }
    }
    var controlledElsewhere: Bool { token == nil && status?.control.owner == "user" }
    private(set) var loading = false
    var failure: String?
    private let api: CloudAPI
    private let base: String
    private var queue: [[String: Any]] = []
    private var sending = false

    init(api: CloudAPI, session: String) {
        self.api = api
        base = "sessions/\(session)/browser"
    }

    func refresh() async {
        let previous = token
        if let next: Status = try? await api.get(base), previous == token, !Task.isCancelled {
            status = next
            if next.control.owner != "user" { token = nil }
        }
    }

    func watch() async {
        struct Frame: Decodable { let data: String; let viewportWidth, viewportHeight: Double? }
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        while !Task.isCancelled {
            if let events = Optional(api.events(base + "/frames")) {
                do {
                    for try await event in events where event.name == "browser.frame" {
                        guard let next = try? decoder.decode(Frame.self, from: event.data),
                              let bytes = Data(base64Encoded: next.data), let image = UIImage(data: bytes) else { continue }
                        frame = image
                        viewport = CGSize(width: next.viewportWidth ?? image.size.width,
                                          height: next.viewportHeight ?? image.size.height)
                    }
                } catch {}
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    static func destination(_ text: String) -> String? {
        var address = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !address.isEmpty, !address.contains(where: \.isWhitespace), !address.contains("\\") else { return nil }
        if !address.contains("://") {
            guard let host = URL(string: "https://" + address)?.host?.lowercased() else { return nil }
            let local = ["localhost", "127.0.0.1", "[::1]"].contains(host)
            address = (local ? "http://" : "https://") + address
        }
        guard let url = URL(string: address), let host = url.host, !host.isEmpty,
              ["http", "https"].contains(url.scheme?.lowercased() ?? ""),
              url.user == nil, url.password == nil else { return nil }
        if let port = url.port, !(1...65535).contains(port) { return nil }
        return address
    }

    func navigate(_ text: String) async {
        guard !controlledElsewhere, !loading else { return }
        guard let address = Self.destination(text) else {
            failure = "请输入不含用户名或密码的 HTTP 或 HTTPS 网址，端口范围为 1–65535。"
            return
        }
        loading = true
        defer { loading = false }
        do {
            _ = try await api.write("POST", base + "/navigate", body: ["url": address, "control_token": token ?? ""])
            await refresh()
        } catch {
            failure = error.localizedDescription
        }
    }

    func resize(_ size: CGSize) async {
        do {
            _ = try await api.write("POST", base + "/viewport", body: ["width": Int(size.width), "height": Int(size.height)])
        } catch {
            failure = error.localizedDescription
        }
    }

    func take() async {
        do {
            let control: Status.Control = try await api.post(base + "/control/acquire", body: [String: String]())
            token = control.controlToken
            await refresh()
        } catch {
            failure = error.localizedDescription
        }
    }

    /// Keeps the lease while the user drives; the server drops it after 12 silent seconds.
    func hold() async {
        while !Task.isCancelled, let token {
            try? await Task.sleep(for: .seconds(4))
            guard !Task.isCancelled else { return }
            do {
                _ = try await api.write("POST", base + "/control/heartbeat", body: ["control_token": token])
            } catch {
                if error is CloudError, self.token == token { self.token = nil }
            }
        }
    }

    func release() async {
        guard let token else { return }
        self.token = nil
        _ = try? await api.write("POST", base + "/control/release", body: ["control_token": token])
        await refresh()
    }

    private func input(_ events: [[String: Any]]) {
        guard token != nil else { return }
        queue += events
        guard !sending else { return }
        sending = true
        Task {
            defer { sending = false }
            while !queue.isEmpty, let token {
                let batch = Array(queue.prefix(32))
                queue.removeFirst(batch.count)
                do {
                    var request = try api.request(base + "/input")
                    request.httpMethod = "POST"
                    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
                    request.httpBody = try JSONSerialization.data(withJSONObject: ["control_token": token, "events": batch])
                    try await api.send(request)
                } catch {
                    guard self.token == token else { continue }
                    queue = []
                    failure = error.localizedDescription
                }
            }
        }
    }

    func click(_ point: CGPoint) {
        let at: [String: Any] = ["x": point.x, "y": point.y, "button": "left", "click_count": 1]
        input([["type": "mouse_move", "x": point.x, "y": point.y, "button": "none"],
               at.merging(["type": "mouse_down", "buttons": 1]) { $1 }, at.merging(["type": "mouse_up", "buttons": 0]) { $1 }])
    }

    func scroll(_ point: CGPoint, by delta: CGSize) {
        guard delta != .zero else { return }
        input([["type": "wheel", "x": point.x, "y": point.y, "delta_x": delta.width, "delta_y": delta.height]])
    }

    private static let named: [String: (key: String, code: Int)] = [
        "\r": ("Enter", 13), "\u{7F}": ("Backspace", 8), "\t": ("Tab", 9), "\u{1B}": ("Escape", 27),
        "\u{1B}[A": ("ArrowUp", 38), "\u{1B}[B": ("ArrowDown", 40), "\u{1B}[C": ("ArrowRight", 39), "\u{1B}[D": ("ArrowLeft", 37),
        "\u{1B}[5~": ("PageUp", 33), "\u{1B}[6~": ("PageDown", 34), "\u{1B}[H": ("Home", 36), "\u{1B}[F": ("End", 35),
        "\u{1B}[3~": ("Delete", 46),
    ]

    /// Accepts what KeyCatcher emits: text, or the terminal sequence of a named key.
    func type(_ text: String) {
        if let key = Self.named[text] {
            let event: [String: Any] = ["key": key.key, "code": key.key, "windows_virtual_key_code": key.code]
            input([event.merging(["type": "key_down"]) { $1 }, event.merging(["type": "key_up"]) { $1 }])
        } else if text.unicodeScalars.allSatisfy({ $0.value >= 0x20 }) {
            input([["type": "text", "text": text]])
        }
    }
}

struct BrowserPane: View {
    @State private var link: BrowserLink
    @State private var address = ""
    @State private var showingURL = false
    @State private var typing = false
    @State private var last = CGSize.zero
    @State private var pane = CGSize.zero
    @FocusState private var editing: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init(api: CloudAPI, session: String) {
        _link = State(initialValue: BrowserLink(api: api, session: session))
    }

    private var driving: Bool { link.token != nil }

    var body: some View {
        VStack(spacing: 10) {
            bar
            GeometryReader { proxy in
                ZStack {
                    if let image = link.frame {
                        page(image, in: proxy.size)
                    } else if link.status?.available == false {
                        EmptySettings(symbol: "safari", title: "云端没有可用的浏览器")
                    } else if link.status?.starting == true || link.loading {
                        CloudLoading(title: "正在打开…")
                    } else {
                        EmptySettings(symbol: "safari", title: "输入网址开始浏览")
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .onChange(of: proxy.size, initial: true) { _, size in pane = size }
            }
            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
            .overlay {
                RoundedRectangle(cornerRadius: 18).strokeBorder(Color.cloudBlue, lineWidth: driving ? 2 : 0)
                    .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: driving)
                    .allowsHitTesting(false)
            }
            .background { KeyCatcher(focused: typing && driving) { link.type($0) } }
            controls
        }
        .padding(.horizontal, 10).padding(.bottom, 10)
        .task {
            repeat {
                await link.refresh()
                if !editing, !link.loading, let url = link.status?.url, url != "about:blank" { address = url }
                try? await Task.sleep(for: .seconds(2))
            } while !Task.isCancelled
        }
        .task(id: link.status?.active) { if link.status?.active == true { await link.watch() } }
        .task(id: link.token) { await link.hold() }
        .onDisappear { Task { await link.release() } }
        .alert("操作未完成", isPresented: Binding(get: { link.failure != nil }, set: { _ in link.failure = nil })) {
            Button("好", role: .cancel) {}
        } message: { Text(link.failure ?? "") }
    }

    private var bar: some View {
        HStack(spacing: 0) {
            Button {
                showingURL = true
            } label: {
                Image(systemName: link.status?.url?.hasPrefix("https://") == true ? "lock.fill" : "globe")
                    .font(.footnote).foregroundStyle(.secondary)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .accessibilityLabel("查看完整网址")
            .disabled(link.status?.url == nil || link.status?.url == "about:blank")
            .popover(isPresented: $showingURL) {
                ScrollView {
                    Text(verbatim: link.status?.url ?? "")
                        .font(.callout).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true).padding()
                }
                .frame(idealWidth: 320, idealHeight: 180)
                .presentationCompactAdaptation(.popover)
            }
            TextField("网址", text: $address, axis: typeSize.isAccessibilitySize && !editing ? .vertical : .horizontal)
                .lineLimit(typeSize.isAccessibilitySize && !editing ? 3 : 1)
                .font(typeSize.isAccessibilitySize ? .caption : .body)
                .accessibilityValue(address)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                .submitLabel(.go).focused($editing)
                .disabled(link.controlledElsewhere || link.loading)
                .onSubmit {
                    let target = address
                    editing = false
                    Task {
                        let first = link.frame == nil
                        await link.navigate(target)
                        if first, link.status?.active == true, pane.width >= 320, pane.height >= 320 { await link.resize(pane) }
                    }
                }
            if link.loading {
                ProgressView().frame(width: 44, height: 44)
            } else if link.status?.active == true {
                Button {
                    if let url = link.status?.url { Task { await link.navigate(url) } }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise").labelStyle(.iconOnly)
                        .font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .disabled(link.controlledElsewhere)
            } else {
                Spacer().frame(width: 14)
            }
        }
        .frame(minHeight: 44)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 22))
    }

    private var controls: some View {
        HStack(spacing: 8) {
            Button {
                Task {
                    if driving { typing = false; await link.release() } else { await link.take() }
                }
            } label: {
                Label(link.controlledElsewhere ? "其他窗口正在控制" : driving ? "交还给 Agent" : "接管", systemImage: driving ? "hand.raised.slash" : "hand.point.up.left")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(driving ? Color.cloudPaper : Color.cloudBlue)
                    .padding(.horizontal, 16).frame(minHeight: 44)
                    .background(driving ? Color.cloudBlue : Color.cloudBlue.opacity(0.1), in: Capsule())
            }
            .buttonStyle(CloudPress())
            .disabled(link.frame == nil || link.controlledElsewhere)
            .opacity(link.frame == nil ? 0.4 : 1)
            if driving {
                Button(typing ? "收起键盘" : "键盘", systemImage: typing ? "keyboard.chevron.compact.down" : "keyboard") {
                    typing.toggle()
                }
                .labelStyle(.iconOnly).frame(width: 44, height: 44)
                .background(Color.primary.opacity(0.06), in: Circle())
            }
            Spacer()
            Menu {
                Button("适应面板", systemImage: "rectangle.arrowtriangle.2.inward") {
                    Task { await link.resize(CGSize(width: max(320, pane.width), height: max(320, pane.height))) }
                }
                Button("桌面 1280 × 800", systemImage: "desktopcomputer") { Task { await link.resize(CGSize(width: 1280, height: 800)) } }
                Button("手机 390 × 844", systemImage: "iphone") { Task { await link.resize(CGSize(width: 390, height: 844)) } }
            } label: {
                Image(systemName: "aspectratio").frame(width: 44, height: 44)
                    .background(Color.primary.opacity(0.06), in: Circle())
            }
            .accessibilityLabel("页面尺寸")
            .disabled(link.status?.active != true)
        }
        .foregroundStyle(.primary)
    }

    private func page(_ image: UIImage, in size: CGSize) -> some View {
        let scale = min(size.width / image.size.width, size.height / image.size.height)
        let shown = CGSize(width: image.size.width * scale, height: image.size.height * scale)
        func point(_ location: CGPoint) -> CGPoint {
            CGPoint(x: min(max(0, location.x / shown.width), 1) * link.viewport.width,
                    y: min(max(0, location.y / shown.height), 1) * link.viewport.height)
        }
        let ratio = link.viewport.width / max(1, shown.width)
        return Image(uiImage: image).resizable().interpolation(.high)
            .frame(width: shown.width, height: shown.height)
            .clipShape(RoundedRectangle(cornerRadius: 18))
            .contentShape(Rectangle())
            .gesture(driving ? SpatialTapGesture().onEnded { link.click(point($0.location)) } : nil)
            .simultaneousGesture(driving ? DragGesture(minimumDistance: 8)
                .onChanged { drag in
                    link.scroll(point(drag.startLocation),
                                by: CGSize(width: (last.width - drag.translation.width) * ratio,
                                           height: (last.height - drag.translation.height) * ratio))
                    last = drag.translation
                }
                .onEnded { _ in last = .zero } : nil)
            .accessibilityLabel(link.status?.title ?? "网页")
    }
}
