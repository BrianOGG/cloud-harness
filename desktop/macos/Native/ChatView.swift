import SwiftUI

struct ChatView: View {
    @Bindable var store: WorkspaceStore

    var body: some View {
        VStack(spacing: 0) {
            if store.selection == nil { WelcomeView(store: store) } else { transcript }
            ComposerView(store: store)
        }
        .background(Color(nsColor: .textBackgroundColor))
    }

    private var transcript: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    ForEach(store.messages) { message in
                        if let row = NativeRegistry.transcriptRow { row(store, message) } else { MessageRow(message: message) }
                    }
                    if !store.liveText.isEmpty {
                        MarkdownText(store.liveText).id("live")
                    } else if store.activeRun?.status == "RUNNING" {
                        HStack(spacing: 8) { ProgressView().controlSize(.small); Text("正在处理…").foregroundStyle(.secondary) }.id("live")
                    }
                    if let run = store.latestRun, run.status == "FAILED", let reason = run.error?.message {
                        Label(reason, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red).font(.callout)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(.horizontal, 24).padding(.vertical, 18)
                .frame(maxWidth: 820)
                .frame(maxWidth: .infinity)
            }
            .overlay { if store.loadingMessages && store.messages.isEmpty { ProgressView() } }
            .onChange(of: store.messages.count) { withAnimation(.easeOut(duration: 0.15)) { proxy.scrollTo("end", anchor: .bottom) } }
            .onChange(of: store.liveText) { proxy.scrollTo("end", anchor: .bottom) }
        }
    }
}

private struct WelcomeView: View {
    let store: WorkspaceStore
    private let suggestions = ["梳理这个项目的结构", "检查最近的改动有没有问题", "为当前模块补充测试", "解释一段我看不懂的代码"]

    var body: some View {
        VStack(spacing: 18) {
            Spacer()
            Image(systemName: "terminal").font(.system(size: 34, weight: .light)).foregroundStyle(.secondary)
            Text("在 \(store.workspace.lastPathComponent) 中开始").font(.title2.weight(.semibold))
            Text(store.workspace.path).font(.callout).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
            HStack(spacing: 8) {
                ForEach(suggestions, id: \.self) { text in
                    Button(text) { store.drafts[""] = text }.buttonStyle(.bordered).controlSize(.large)
                }
            }
            .padding(.top, 6)
            Spacer()
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct MessageRow: View {
    let message: SessionMessage

    var body: some View {
        switch (message.role, message.kind) {
        case ("user", _):
            HStack {
                Spacer(minLength: 60)
                Text(message.content).textSelection(.enabled)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(.quinary, in: RoundedRectangle(cornerRadius: 12))
            }
        case (_, "response"), (_, "question"):
            MarkdownText(message.content)
        case (_, "approval_requested"):
            Label(message.content.isEmpty ? "需要你的批准" : message.content, systemImage: "shield.lefthalf.filled")
                .font(.callout).foregroundStyle(.orange)
        default:
            if !message.content.isEmpty {
                Text(message.content).font(.callout).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .center)
            }
        }
    }
}
