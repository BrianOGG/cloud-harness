import SwiftUI
import UniformTypeIdentifiers
import WebKit

/// Give each preview a private origin. The helper resolves workspace paths,
/// including symlinks, and its credentials never enter the web view.
struct HTMLPreview: NSViewRepresentable {
    let file: WorkspaceFileContent
    let api: APIClient
    let session: String?
    @Environment(\.openURL) private var openURL

    func makeCoordinator() -> Coordinator {
        Coordinator(self)
    }

    func makeNSView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.setURLSchemeHandler(context.coordinator, forURLScheme: "workspace")
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.load(URLRequest(url: context.coordinator.document))
        return view
    }

    func updateNSView(_ view: WKWebView, context: Context) {}

    @MainActor
    final class Coordinator: NSObject, WKURLSchemeHandler, WKNavigationDelegate {
        private let preview: HTMLPreview
        let document: URL
        private var requests: [ObjectIdentifier: Task<Void, Never>] = [:]

        init(_ preview: HTMLPreview) {
            self.preview = preview
            document = URL(string: "workspace://local/")!.appendingPathComponent(preview.file.path)
        }

        func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
            guard let url = task.request.url, url.host == "local" else {
                task.didFailWithError(URLError(.badURL))
                return
            }
            let path = String(url.path(percentEncoded: false).dropFirst())
            let id = ObjectIdentifier(task)
            requests[id] = Task {
                defer { requests[id] = nil }
                do {
                    let data: Data
                    let mime: String
                    if path == preview.file.path {
                        data = Data((preview.file.content ?? "").utf8)
                        mime = "text/html; charset=utf-8"
                    } else {
                        guard let type = UTType(filenameExtension: url.pathExtension),
                              type.conforms(to: .image) || type.conforms(to: .font) ||
                              ["css", "js", "mjs"].contains(url.pathExtension.lowercased()),
                              let contentType = type.preferredMIMEType else { throw URLError(.unsupportedURL) }
                        data = try await preview.api.fileData(session: preview.session, path: path)
                        mime = contentType
                    }
                    guard !Task.isCancelled else { return }
                    let policy = "default-src 'none'; img-src workspace: data:; style-src workspace: 'unsafe-inline'; font-src workspace: data:; script-src workspace: 'unsafe-inline'; base-uri 'none'; form-action 'none'"
                    let headers = ["Content-Type": mime, "Content-Security-Policy": policy, "Cache-Control": "no-store"]
                    guard let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: headers)
                    else { throw URLError(.badServerResponse) }
                    task.didReceive(response)
                    task.didReceive(data)
                    task.didFinish()
                } catch {
                    if !Task.isCancelled { task.didFailWithError(error) }
                }
            }
        }

        func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {
            requests.removeValue(forKey: ObjectIdentifier(task))?.cancel()
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { decisionHandler(.cancel); return }
            if url.scheme == document.scheme, url.host == document.host, url.path == document.path {
                decisionHandler(.allow)
                return
            }
            decisionHandler(.cancel)
            guard action.navigationType == .linkActivated else { return }
            if url.scheme == "workspace", url.host == "local" {
                let file = URL(fileURLWithPath: preview.file.workspace).appendingPathComponent(url.path)
                preview.openURL(file)
            } else if url.scheme == "https" || url.scheme == "http" {
                preview.openURL(url)
            }
        }
    }
}
