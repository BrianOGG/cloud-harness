import AppKit
import SwiftUI
import WebKit

@MainActor
@Observable
final class PreviewModel {
    let api: APIClient
    let session: String?
    var status: PreviewStatus?
    var target = ""
    var error: String?
    var busy = false
    /// The page currently shown, on this Mac's loopback interface.
    var page: URL?
    var reloads = 0
    @ObservationIgnored private var loadedPage: URL?
    @ObservationIgnored private var loadedReloads = -1
    @ObservationIgnored lazy var webView: WKWebView = {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        return WKWebView(frame: .zero, configuration: configuration)
    }()

    init(api: APIClient, session: String?) {
        self.api = api
        self.session = session
    }

    func syncWebView(to page: URL, reloads: Int) {
        guard loadedPage != page || loadedReloads != reloads else { return }
        loadedPage = page
        loadedReloads = reloads
        webView.load(URLRequest(url: page, cachePolicy: .reloadIgnoringLocalCacheData))
    }

    func refresh() async {
        do {
            let next = try await api.previewPorts(session: session)
            status = next
            if next.activePort > 0 {
                page = Self.local(next.activePort, next.activePath ?? "/")
            } else if next.enabled {
                page = nil
            }
            error = nil
        } catch { self.error = panelMessage(error) }
    }

    static func local(_ port: Int, _ path: String) -> URL? {
        URL(string: "http://127.0.0.1:\(port)" + (path.hasPrefix("/") ? path : "/" + path))
    }

    /// Accepts `8000`, `localhost:5173/app` or a full loopback URL.
    static func parse(_ text: String) -> (port: Int, path: String)? {
        let value = text.trimmingCharacters(in: .whitespaces)
        if let port = Int(value) { return (1...65535).contains(port) ? (port, "/") : nil }
        guard let url = URLComponents(string: value.contains("://") ? value : "http://" + value), let port = url.port,
              ["localhost", "127.0.0.1", "[::1]", "::1"].contains(url.host ?? "") else { return nil }
        return (port, (url.path.isEmpty ? "/" : url.percentEncodedPath) + (url.percentEncodedQuery.map { "?" + $0 } ?? ""))
    }

    func connect(port: Int, path: String = "/") async {
        busy = true
        defer { busy = false }
        // The shared preview origin follows the same target when the service exposes one.
        if status?.enabled == true {
            do { status = try await api.setPreviewTarget(session: session, port: port, path: path) }
            catch { self.error = panelMessage(error); return }
        }
        error = nil
        page = Self.local(port, path)
        reloads += 1
    }

    func submit() async {
        guard let parsed = Self.parse(target) else {
            error = "请输入本地端口号或 localhost 地址，例如 8000 或 http://localhost:5173/app"
            return
        }
        await connect(port: parsed.port, path: parsed.path)
    }

    func disconnect() async {
        if status?.enabled == true {
            do { status = try await api.setPreviewTarget(session: session, port: 0, path: "/") }
            catch { self.error = "断开端口预览失败。" }
        }
        page = nil
    }
}

struct PreviewPanel: View {
    let model: PreviewModel

    var body: some View {
        @Bindable var model = model
        HSplitView {
            List {
                Section("监听端口") {
                    ForEach(model.status?.listeningPorts ?? []) { item in
                        Button { Task { await model.connect(port: item.port) } } label: {
                            HStack {
                                Image(systemName: model.page?.port == item.port ? "dot.radiowaves.left.and.right" : "circle.dotted")
                                    .foregroundStyle(model.page?.port == item.port ? Color.accentColor : .secondary)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(verbatim: ":\(item.port)").font(.body.monospacedDigit())
                                    Text(item.process.flatMap { $0.isEmpty ? nil : $0 } ?? item.address).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                                }
                                Spacer()
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain).help("预览 \(item.address)")
                    }
                    if model.status?.listeningPorts.isEmpty == true {
                        Text("当前工作区未检测到本地服务，可手动输入端口").font(.callout).foregroundStyle(.secondary)
                    }
                }
            }
            .listStyle(.sidebar)
            .frame(minWidth: 125, idealWidth: 160, maxWidth: 260)
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    TextField("输入端口，如 8000 或 localhost:5173/app", text: $model.target)
                        .textFieldStyle(.roundedBorder).onSubmit { Task { await model.submit() } }
                    Button("预览") { Task { await model.submit() } }.disabled(model.busy || model.target.isEmpty)
                    if model.busy { ProgressView().controlSize(.small) }
                    Button("重新载入", systemImage: "arrow.triangle.2.circlepath") { model.reloads += 1 }
                        .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small)
                        .keyboardShortcut("r", modifiers: .command).disabled(model.page == nil).help("重新载入页面（⌘R）")
                    Menu {
                        Button("重新扫描", systemImage: "arrow.clockwise") { Task { await model.refresh() } }
                        Button("在浏览器中打开", systemImage: "safari") { if let page = model.page { NSWorkspace.shared.open(page) } }
                            .disabled(model.page == nil)
                        Divider()
                        Button("断开", systemImage: "xmark.circle") { Task { await model.disconnect() } }
                            .disabled(model.page == nil)
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .menuStyle(.borderlessButton)
                    .controlSize(.small)
                    .help("预览操作")
                }
                .padding(.horizontal, 12).padding(.vertical, 8).background(.bar)
                if let error = model.error { PanelError(message: error) }
                Divider()
                if let page = model.page {
                    PreviewWebView(model: model, url: page, reloads: model.reloads)
                    HStack(spacing: 8) {
                        Text(page.absoluteString).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).textSelection(.enabled)
                        Spacer()
                        if let shared = model.status?.previewUrl ?? model.status?.publicUrl, !shared.isEmpty, let link = URL(string: shared) {
                            Link("共享预览地址", destination: link).font(.caption).help(shared)
                        }
                    }
                    .padding(.horizontal, 12).padding(.vertical, 5).background(.bar)
                } else {
                    ContentUnavailableView("本地端口预览", systemImage: "network", description: Text("从左侧选择一个监听端口，或输入端口号，直接加载这台 Mac 上的开发服务器。"))
                }
            }
            .frame(minWidth: 200, maxWidth: .infinity, maxHeight: .infinity)
        }
        .task {
            while !Task.isCancelled {
                await model.refresh()
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }
}

/// The previewed page is the user's own web app, so it is rendered by WebKit.
private struct PreviewWebView: NSViewRepresentable {
    let model: PreviewModel
    let url: URL
    let reloads: Int

    func makeNSView(context: Context) -> WKWebView { model.webView }

    func updateNSView(_ view: WKWebView, context: Context) {
        model.syncWebView(to: url, reloads: reloads)
    }
}
