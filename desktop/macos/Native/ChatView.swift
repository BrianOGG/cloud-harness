import AppKit
import SwiftUI

struct ChatView: View {
    @Bindable var store: WorkspaceStore
    @State private var historyID: String?
    @State private var readingEarlier = false
    private var followsLatest: Bool { historyID == nil && !readingEarlier }

    var body: some View {
        Group {
            if store.selection == nil {
                VStack(spacing: 0) {
                    Spacer(minLength: 0)
                    WelcomeView(store: store)
                        .padding(.bottom, NativeDesign.space5)
                    if store.needsProvider {
                        Button("添加模型服务", systemImage: "plus") { store.showSettings(pane: NativeSettings.providers) }
                            .buttonStyle(.borderedProminent)
                    } else {
                        ComposerView(store: store, centered: true)
                    }
                    Spacer(minLength: NativeDesign.space5)
                }
            } else {
                VStack(spacing: 0) {
                    GeometryReader { viewport in
                        transcript
                            .frame(width: viewport.size.width, height: viewport.size.height)
                    }
                    ComposerView(store: store)
                }
            }
        }
        .onChange(of: store.selection) {
            historyID = nil
            readingEarlier = false
        }
        .coordinateSpace(name: "chat")
        .background(NativeDesign.canvas)
    }

    private var transcript: some View {
        let turns = Dictionary(grouping: store.messages, by: \.runId)
        return ScrollViewReader { proxy in
            ScrollView {
                // A streaming reply can grow by many screenfuls. Keep actual row
                // heights so scrolling away cannot invalidate lazy height estimates.
                VStack(alignment: .leading, spacing: 18) {
                    ForEach(store.messages) { message in
                        if let row = NativeRegistry.transcriptRow {
                            let turn = message.runId == nil ? [message] : turns[message.runId] ?? [message]
                            row(store, message, turn)
                                .id(message.id)
                        } else {
                            MessageRow(message: message)
                        }
                    }
                    if !store.liveText.isEmpty {
                        MarkdownText(store.liveText)
                    }
                    if store.activeRun?.status == "RUNNING" {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.small)
                            Text(store.liveText.isEmpty ? "正在处理…" : "正在生成…").font(.callout).foregroundStyle(.secondary)
                        }
                    }
                    if let run = store.latestRun, run.status == "FAILED", let reason = run.error?.message {
                        InlineErrorCard(reason) {
                            let runs = RunsStore.of(store)
                            if let detail = runs.detail(run.id) {
                                runs.rewind = RewindRequest(run: detail, retry: true)
                            }
                        }
                    }
                    if let run = store.latestRun, run.status == "CANCELLED" {
                        if let partial = store.stoppedReplies[run.id] { MarkdownText(partial) }
                        Label("已停止", systemImage: "stop.circle").font(.callout).foregroundStyle(.secondary)
                    }
                    Color.clear.frame(height: 12).id("end")
                }
                .padding(.horizontal, 28).padding(.vertical, 24)
                .background(TranscriptScrollObserver(readingEarlier: $readingEarlier))
                .frame(maxWidth: NativeDesign.contentWidth)
                .frame(maxWidth: .infinity)
            }
            .overlay { if store.loadingMessages && store.messages.isEmpty { ProgressView() } }
            .overlay(alignment: .leading) {
                GeometryReader { pane in
                    let prompts = store.messages.filter { $0.role == "user" }
                    if prompts.count > 1 && pane.size.width >= NativeDesign.contentWidth + 40 {
                        HistoryRail(prompts: prompts, turns: turns, selected: historyID) { id in
                            historyID = id
                            proxy.scrollTo(id, anchor: .top)
                        }
                    }
                }
            }
            .safeAreaInset(edge: .bottom, spacing: 0) {
                if !followsLatest {
                    Button("回到最新", systemImage: "arrow.down") {
                        historyID = nil
                        readingEarlier = false
                        proxy.scrollTo("end", anchor: .bottom)
                    }
                    .controlSize(.small)
                    .padding(.vertical, 4)
                    .frame(maxWidth: .infinity)
                    .background(NativeDesign.canvas)
                }
            }
            .onChange(of: store.messages.count) {
                guard !readingEarlier else { return }
                if let historyID, store.messages.contains(where: { $0.id == historyID }) { return }
                historyID = nil
                proxy.scrollTo("end", anchor: .bottom)
            }
            .onChange(of: store.liveText) { if followsLatest { proxy.scrollTo("end", anchor: .bottom) } }
            .onChange(of: store.blockedRun?.id) { if followsLatest { proxy.scrollTo("end", anchor: .bottom) } }
        }
    }
}

private struct HistoryRail: View {
    let prompts: [SessionMessage]
    let turns: [String?: [SessionMessage]]
    let selected: String?
    let jump: (String) -> Void
    @State private var hovered: SessionMessage?
    @State private var pointerY: CGFloat = 0

    var body: some View {
        GeometryReader { bounds in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(prompts) { prompt in
                        let active = prompt.id == (hovered?.id ?? selected ?? prompts.last?.id)
                        Button {
                            jump(prompt.id)
                        } label: {
                            Capsule().fill(Color.primary.opacity(active ? 0.75 : 0.22))
                                .frame(width: active ? 14 : 8, height: 2)
                                .frame(width: 26, height: 20)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(String(prompt.content.prefix(100)))
                        .onHover { inside in
                            if inside { hovered = prompt }
                            else if hovered?.id == prompt.id { hovered = nil }
                        }
                    }
                }
            }
            .scrollIndicators(.hidden)
            .frame(width: 26, height: min(bounds.size.height, CGFloat(prompts.count) * 20))
            .frame(height: bounds.size.height)
            .onContinuousHover { phase in
                if case .active(let point) = phase { pointerY = point.y }
                else { hovered = nil }
            }
            if let hovered {
                VStack(alignment: .leading, spacing: 5) {
                    Text(hovered.content).fontWeight(.medium).lineLimit(2)
                    if let id = hovered.runId,
                       let reply = turns[id]?.last(where: { $0.kind == "response" }) {
                        Text(reply.content).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
                .font(.callout)
                .padding(10).frame(width: 240, alignment: .leading)
                .nativeFloatingCard(radius: 10, shadow: true)
                .position(x: 150, y: min(max(50, pointerY), bounds.size.height - 50))
                .allowsHitTesting(false)
            }
        }
        .frame(width: 26)
    }
}

private struct WelcomeView: View {
    let store: WorkspaceStore

    var body: some View {
        VStack(spacing: 10) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable()
                .frame(width: 46, height: 46)
                .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
                .shadow(color: .black.opacity(0.08), radius: 6, y: 2)
            Text(store.needsProvider ? "添加模型服务后即可开始对话" : "今天想构建什么？")
                .font(.system(size: 17, weight: .medium))
            HStack(spacing: 4) {
                Button {
                    (NSApp.delegate as? DesktopApp)?.presentWorkspaceChooser(newChat: true)
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "folder")
                        Text("项目：" + store.workspace.lastPathComponent)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        Image(systemName: "chevron.down").font(.caption2)
                    }
                    .font(.callout)
                    .foregroundStyle(.secondary)
                }
                .buttonStyle(NativeQuietButtonStyle())
                .fixedSize(horizontal: false, vertical: true)
                .disabled(!store.api.local)
                .accessibilityLabel("切换工作区，当前为" + store.workspace.path)
                .help(store.workspace.path)
                if !store.needsProvider { worktreeToggle }
            }
        }
        .frame(maxWidth: NativeDesign.emptyComposerWidth)
    }

    private var worktreeToggle: some View {
        let isolated = store.isolateNewSession
        return Button {
            if store.api.local && !isolated && !FileManager.default.fileExists(atPath: store.workspace.appendingPathComponent(".git").path) {
                store.errorMessage = "隔离工作树需要有提交记录的 Git 仓库。请打开仓库根目录，或直接在当前文件夹中开始对话。"
                return
            }
            store.isolateNewSession.toggle()
        } label: {
            Image(systemName: "arrow.triangle.branch")
                .font(.system(size: 15)).frame(width: 30, height: 30)
                .background(Color.primary.opacity(isolated ? 0.09 : 0), in: RoundedRectangle(cornerRadius: 8))
                .overlay(alignment: .bottomTrailing) {
                    if isolated { Image(systemName: "checkmark.circle.fill").font(.caption2) }
                }
                .contentShape(Rectangle())
        }
        .buttonStyle(NativeQuietButtonStyle()).disabled(store.sending)
        .accessibilityLabel("新建隔离工作树")
        .accessibilityValue(isolated ? "已开启" : "已关闭")
        .accessibilityAddTraits(isolated ? .isSelected : [])
        .help(isolated ? "已开启隔离工作树，点击关闭" : "新建隔离工作树，在独立分支中修改")
    }
}

private struct MessageRow: View {
    let message: SessionMessage
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        switch (message.role, message.kind) {
        case ("user", _):
            HStack {
                Spacer(minLength: 80)
                Text(message.content).textSelection(.enabled)
                    .font(.system(size: 13.5))
                    .padding(.horizontal, 13).padding(.vertical, 8)
                    .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
        case (_, "response"), (_, "question"):
            MarkdownText(message.content)
        case (_, "approval_requested"):
            Label(message.content.isEmpty ? "需要你的批准" : message.content, systemImage: "shield.lefthalf.filled")
                .font(.callout).foregroundStyle(.orange)
        default:
            if !message.content.isEmpty {
                Text(message.content).font(.caption).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .center)
            }
        }
    }
}

struct InlineErrorCard: View {
    let message: String
    let retry: (() -> Void)?
    init(_ message: String, retry: (() -> Void)? = nil) {
        self.message = message
        self.retry = retry
    }

    private var reason: String {
        guard let start = message.firstIndex(of: "{"), let end = message.lastIndex(of: "}"), start < end,
              let object = try? JSONSerialization.jsonObject(with: Data(message[start...end].utf8)) as? [String: Any] else { return message }
        let error = object["error"] as? [String: Any]
        return error?["message"] as? String ?? object["message"] as? String ?? object["error"] as? String ?? "模型服务请求失败"
    }

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "xmark.circle").foregroundStyle(.red)
            VStack(alignment: .leading, spacing: 6) {
                Text(reason).font(.callout).textSelection(.enabled)
                if reason != message {
                    DisclosureGroup("原始错误") { Text(message).font(.caption.monospaced()).textSelection(.enabled) }
                }
            }
            if let retry { Button("重试本轮", action: retry) }
            Spacer()
        }
        .padding(NativeDesign.space3)
        .nativeFloatingCard(radius: NativeDesign.radiusMedium, shadow: false)
    }
}


/// Only user scrolling changes the follow preference. New text also changes
/// the document bounds, so measuring its height alone would stop streaming.
struct TranscriptScrollObserver: NSViewRepresentable {
    @Binding var readingEarlier: Bool

    final class Probe: NSView {
        var changed: ((Bool) -> Void)?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            NotificationCenter.default.removeObserver(self, name: NSScrollView.didLiveScrollNotification, object: nil)
            guard window != nil else { return }
            NotificationCenter.default.addObserver(self, selector: #selector(scrolled),
                name: NSScrollView.didLiveScrollNotification, object: nil)
        }

        @objc private func scrolled(_ note: Notification) {
            guard let scroll = note.object as? NSScrollView, scroll === enclosingScrollView,
                  let document = scroll.documentView else { return }
            let visible = scroll.documentVisibleRect
            let gap = document.isFlipped ? document.bounds.maxY - visible.maxY : visible.minY - document.bounds.minY
            changed?(gap > 24)
        }
    }

    func makeNSView(context: Context) -> Probe { Probe() }

    func updateNSView(_ view: Probe, context: Context) {
        view.changed = { if readingEarlier != $0 { readingEarlier = $0 } }
    }
}
