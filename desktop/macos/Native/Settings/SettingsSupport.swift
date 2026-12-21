import AppKit
import SwiftUI

// MARK: Transport helpers shared by the settings panes

extension APIClient {
    static let settingsDecoder: JSONDecoder = {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }()

    static let settingsEncoder: JSONEncoder = {
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        return encoder
    }()

    static func segment(_ value: String) -> String { escape(value) }

    static func query(_ items: [(String, String?)]) -> String {
        var components = URLComponents()
        components.queryItems = items.compactMap { name, value in value.map { URLQueryItem(name: name, value: $0) } }
        guard let text = components.percentEncodedQuery, !text.isEmpty else { return "" }
        // URLComponents leaves "+" alone, which the server reads as a space.
        return "?" + text.replacingOccurrences(of: "+", with: "%2B")
    }

    private func data(_ method: String, _ path: String, body: Data?) async throws -> Data {
        // A bodiless POST still needs JSON so the server never sees a form content type.
        let payload = body ?? (method == "GET" ? nil : Data("{}".utf8))
        return try await send(request(path, method: method, body: payload))
    }

    func fetch<T: Decodable>(_ path: String) async throws -> T {
        try Self.settingsDecoder.decode(T.self, from: try await data("GET", path, body: nil))
    }

    func call<T: Decodable>(_ method: String, _ path: String, json: [String: Any] = [:]) async throws -> T {
        let body = try JSONSerialization.data(withJSONObject: json)
        return try Self.settingsDecoder.decode(T.self, from: try await data(method, path, body: body))
    }

    func call<T: Decodable, B: Encodable>(_ method: String, _ path: String, body: B) async throws -> T {
        let payload = try Self.settingsEncoder.encode(body)
        return try Self.settingsDecoder.decode(T.self, from: try await data(method, path, body: payload))
    }

    func run(_ method: String, _ path: String, json: [String: Any] = [:]) async throws {
        _ = try await data(method, path, body: try JSONSerialization.data(withJSONObject: json))
    }

    func run<B: Encodable>(_ method: String, _ path: String, body: B) async throws {
        _ = try await data(method, path, body: try Self.settingsEncoder.encode(body))
    }

    /// Absolute URL of a path on the helper origin, for values the server must echo back (OAuth callback).
    func absoluteURL(_ path: String) -> String { request(path).url?.absoluteString ?? path }
}

func settingsErrorText(_ error: Error) -> String {
    (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
}

func isCancellation(_ error: Error) -> Bool {
    error is CancellationError || (error as? URLError)?.code == .cancelled
}

// MARK: Formatting

enum SettingsFormat {
    static func integer(_ value: Int) -> String { value.formatted(.number.grouping(.automatic)) }

    static func compact(_ value: Int) -> String {
        let number = Double(value)
        if value <= 0 { return "0" }
        if number >= 1_000_000_000 { return String(format: "%.2fB", number / 1_000_000_000) }
        if number >= 1_000_000 { return String(format: number >= 10_000_000 ? "%.1fM" : "%.2fM", number / 1_000_000) }
        if number >= 10_000 { return String(format: "%.1fK", number / 1_000) }
        if number >= 1_000 { return String(format: "%.2fK", number / 1_000) }
        return integer(value)
    }

    static func rate(_ value: Double?) -> String {
        guard let value, value.isFinite else { return "未上报" }
        let percent = min(100, max(0, value * 100))
        return percent == 0 || percent == 100 ? "\(Int(percent))%" : String(format: "%.1f%%", percent)
    }

    static func speed(_ value: Double?) -> String {
        guard let value, value.isFinite, value > 0 else { return "—" }
        return (value >= 100 ? integer(Int(value.rounded())) : String(format: "%.1f", value)) + " tok/s"
    }

    static func usd(_ value: Double) -> String {
        value.formatted(.currency(code: "USD").precision(.fractionLength(0...4)))
    }

    static func tokenLimit(_ tokens: Int?) -> String {
        guard let tokens, tokens > 0 else { return "" }
        func trim(_ value: Double, _ digits: Int) -> String {
            let text = String(format: "%.\(digits)f", value)
            return text.contains(".") ? text.replacingOccurrences(of: "\\.?0+$", with: "", options: .regularExpression) : text
        }
        if tokens >= 1_000_000 {
            if tokens % 1_000 != 0, tokens % 1_048_576 == 0 { return "\(tokens / 1_048_576)M" }
            return trim(Double(tokens) / 1_000_000, 2) + "M"
        }
        if tokens >= 1_000 {
            if tokens % 1_000 != 0, tokens % 1_024 == 0 { return "\(tokens / 1_024)K" }
            return trim(Double(tokens) / 1_000, 1) + "K"
        }
        return String(tokens)
    }

    private static let iso: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter
    }()
    private static let isoPlain = ISO8601DateFormatter()

    static func date(_ text: String?) -> Date? {
        guard let text, !text.isEmpty else { return nil }
        return iso.date(from: text) ?? isoPlain.date(from: text)
    }

    static func timestamp(_ text: String?) -> String {
        guard let date = date(text) else { return "时间未知" }
        return date.formatted(date: .numeric, time: .shortened)
    }

    static func timestamp(unix seconds: Int) -> String {
        guard seconds > 0 else { return "—" }
        return Date(timeIntervalSince1970: TimeInterval(seconds)).formatted(date: .numeric, time: .shortened)
    }
}

// MARK: Shared views

/// Each settings pane scrolls beneath a fixed header in the main window.
struct SettingsPage<Actions: View, Content: View>: View {
    @Environment(WorkspaceStore.self) private var store
    @State private var searching = false
    @FocusState private var searchFocused: Bool
    private let columnWidth: CGFloat = 704
    private let search: Binding<String>?
    private let prompt: String
    private let actions: Actions
    private let content: Content

    init(search: Binding<String>? = nil, prompt: String = "搜索",
         @ViewBuilder actions: () -> Actions, @ViewBuilder content: () -> Content) {
        self.search = search
        self.prompt = prompt
        self.actions = actions()
        self.content = content()
    }

    init(@ViewBuilder content: () -> Content) where Actions == EmptyView {
        self.init(actions: { EmptyView() }, content: content)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                let title = NativeRegistry.settingsPanes.first { $0.id == store.settingsPane }?.title ?? "设置"
                Text(title)
                    .font(.system(size: 21, weight: .medium))
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                if let search {
                    SettingsHeaderButton("搜索", systemImage: "magnifyingglass", help: prompt + "（⌘F）") {
                        if searching && searchFocused {
                            search.wrappedValue = ""
                            searching = false
                        } else {
                            searching = true
                            searchFocused = true
                        }
                    }
                    .keyboardShortcut("f")
                }
                actions
            }
            .frame(maxWidth: columnWidth)
            .padding(.horizontal, 28)
            .padding(.top, 24)
            .frame(maxWidth: .infinity, minHeight: 90)
            .background { WindowDragRegion() }
            if let search, searching || !search.wrappedValue.isEmpty {
                HStack(spacing: 6) {
                    Image(systemName: "magnifyingglass")
                        .foregroundStyle(.secondary)
                    TextField(prompt, text: search)
                        .textFieldStyle(.plain)
                        .focused($searchFocused)
                        .onAppear { searchFocused = true }
                        .onExitCommand { search.wrappedValue = ""; searching = false }
                    SettingsHeaderButton("关闭搜索", systemImage: "xmark") {
                        search.wrappedValue = ""
                        searching = false
                    }
                }
                .font(.body)
                .padding(.horizontal, 10)
                .frame(height: 32)
                .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
                .frame(maxWidth: columnWidth)
                .padding(.horizontal, 28)
                .padding(.top, 4)
            }
            GeometryReader { bounds in
                let compact = bounds.size.height < 400
                ScrollView {
                    VStack(alignment: .leading, spacing: compact ? 10 : 18) { content }
                        .frame(maxWidth: columnWidth, alignment: .leading)
                        .padding(.horizontal, 28)
                        .frame(maxWidth: .infinity)
                        .padding(.top, 12)
                        .padding(.bottom, compact ? 12 : 24)
                        .frame(minHeight: bounds.size.height, alignment: .top)
                }
                .scrollIndicators(.hidden)
            }
        }
    }
}

/// Fill the space below filters and notices, growing the scrollable page
/// when the description or actions need more room.
struct SettingsEmptyState<Actions: View>: View {
    let title: String
    let systemImage: String
    let detail: String
    @ViewBuilder var actions: Actions

    var body: some View {
        VStack(spacing: 10) {
            Image(systemName: systemImage)
                .font(.system(size: 30))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(title).font(.system(size: 17, weight: .semibold)).accessibilityAddTraits(.isHeader)
            Text(detail).font(.body).foregroundStyle(.secondary)
            if Actions.self != EmptyView.self {
                HStack(spacing: 10) { actions }
                    .padding(.top, 4)
            }
        }
        .multilineTextAlignment(.center)
        .frame(maxWidth: 360)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct SettingsSegments<Value: Hashable>: View {
    let title: String
    @Binding var selection: Value
    let options: [(value: Value, label: String)]
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 2) {
            ForEach(options, id: \.value) { option in
                let selected = selection == option.value
                Button {
                    selection = option.value
                } label: {
                    Text(option.label).font(.callout)
                        .foregroundStyle(selected ? Color.primary : Color.secondary)
                        .padding(.horizontal, 9)
                        .frame(height: 24)
                        .background {
                            if selected {
                                RoundedRectangle(cornerRadius: 6)
                                    .fill(NativeDesign.hoverFill(colorScheme: scheme))
                            }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(NativeQuietButtonStyle())
                .accessibilityAddTraits(selected ? .isSelected : [])
            }
        }
        .fixedSize()
        .padding(2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
    }
}

struct SettingsHeaderButton: View {
    let title: String
    let systemImage: String
    var help: String?
    var action: () -> Void

    init(_ title: String, systemImage: String, help: String? = nil, action: @escaping () -> Void) {
        self.title = title
        self.systemImage = systemImage
        self.help = help
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.system(size: 14))
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(NativeQuietButtonStyle())
        .accessibilityLabel(title)
        .help(help ?? title)
    }
}

struct SettingsCard<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) { content }
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct SettingsSectionTitle: View {
    let title: String
    var detail: String?

    init(_ title: String, detail: String? = nil) {
        self.title = title
        self.detail = detail
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).font(.headline)
            if let detail { Text(detail).font(.subheadline).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
        }
    }
}

struct SettingsBanner: View {
    enum Kind { case error, notice }
    let kind: Kind
    let text: String
    var retry: (() -> Void)?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: kind == .error ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                .foregroundStyle(kind == .error ? Color.red : Color.green)
            Text(text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            if let retry { Button("重试", action: retry).controlSize(.small) }
        }
        .font(.callout)
        .padding(.vertical, 6)
        .accessibilityElement(children: .combine)
    }
}

struct SettingsChip: View {
    let text: String
    var tint: Color = .secondary

    init(_ text: String, tint: Color = .secondary) {
        self.text = text
        self.tint = tint
    }

    var body: some View {
        Text(text)
            .font(.caption)
            .foregroundStyle(tint)
    }
}

struct SettingsStatTile: View {
    let label: String
    let value: String
    let note: String
    var help: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            Text(value).font(.title2.weight(.semibold)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.6)
            Text(note).font(.caption).foregroundStyle(.secondary).monospacedDigit().lineLimit(2)
        }
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, minHeight: 76, alignment: .topLeading)
        .help(help ?? "")
        .accessibilityElement(children: .combine)
    }
}

struct SettingsStatGrid<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: 2), spacing: 12) { content }
    }
}

/// Wrapping row of small items (chips, tags).
struct SettingsFlowLayout: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(proposal.width ?? .infinity, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        for (index, origin) in arrange(bounds.width, subviews).origins.enumerated() {
            subviews[index].place(at: CGPoint(x: bounds.minX + origin.x, y: bounds.minY + origin.y), proposal: .unspecified)
        }
    }

    private func arrange(_ width: CGFloat, _ subviews: Subviews) -> (size: CGSize, origins: [CGPoint]) {
        var origins: [CGPoint] = []
        var x: CGFloat = 0, y: CGFloat = 0, row: CGFloat = 0, widest: CGFloat = 0
        for view in subviews {
            let size = view.sizeThatFits(.unspecified)
            if x > 0, x + size.width > width { x = 0; y += row + spacing; row = 0 }
            origins.append(CGPoint(x: x, y: y))
            x += size.width + spacing
            row = max(row, size.height)
            widest = max(widest, x - spacing)
        }
        // Keep the wrapping width identical during measurement and placement.
        return (CGSize(width: width.isFinite ? width : widest, height: y + row), origins)
    }
}

extension View {
    /// Destructive confirmation attached to the item being deleted.
    func deleteConfirmation<Item: Identifiable>(_ title: @escaping (Item) -> String, message: String, item: Binding<Item?>,
                                                 action: @escaping (Item) -> Void) -> some View {
        confirmationDialog(item.wrappedValue.map(title) ?? "", isPresented: Binding(get: { item.wrappedValue != nil }, set: { if !$0 { item.wrappedValue = nil } }),
                           titleVisibility: .visible, presenting: item.wrappedValue) { value in
            Button("删除", role: .destructive) { action(value) }
            Button("取消", role: .cancel) {}
        } message: { _ in Text(message) }
    }
}
