import AppKit
import SwiftUI

struct ChatView: View {
    @Bindable var store: WorkspaceStore

    var body: some View {
        Group {
            if store.selection == nil {
                VStack(spacing: 0) {
                    Spacer(minLength: 0)
                    WelcomeView(store: store)
                        .padding(.bottom, NativeDesign.space5)
                    ComposerView(store: store, centered: true)
                    Spacer(minLength: NativeDesign.space5)
                }
            } else {
                VStack(spacing: 0) {
                    transcript
                    ComposerView(store: store)
                }
            }
        }
        .background(NativeDesign.canvas)
    }

    private var transcript: some View {
        let turns = Dictionary(grouping: store.messages, by: \.runId)
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 18) {
                    ForEach(store.messages) { message in
                        if let row = NativeRegistry.transcriptRow {
                            let turn = message.runId == nil ? [message] : turns[message.runId] ?? [message]
                            row(store, message, turn)
                        } else {
                            MessageRow(message: message)
                        }
                    }
                    if !store.liveText.isEmpty {
                        MarkdownText(store.liveText)
                    } else if store.activeRun?.status == "RUNNING" {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.small)
                            Text("正在处理…").font(.callout).foregroundStyle(.secondary)
                        }
                    }
                    if let run = store.latestRun, run.status == "FAILED", let reason = run.error?.message {
                        InlineErrorCard(reason)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(.horizontal, 28).padding(.vertical, 24)
                .frame(maxWidth: NativeDesign.contentWidth)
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

    var body: some View {
        VStack(spacing: 10) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable()
                .frame(width: 46, height: 46)
                .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
                .shadow(color: .black.opacity(0.08), radius: 6, y: 2)
            Text("要构建什么？")
                .font(.system(size: 17, weight: .medium))
            Text(store.workspace.lastPathComponent)
                .font(.callout)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .frame(maxWidth: NativeDesign.emptyComposerWidth)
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
    init(_ message: String) { self.message = message }

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "xmark.circle").foregroundStyle(.red)
            Text(message).font(.callout).foregroundStyle(.primary).textSelection(.enabled)
            Spacer()
        }
        .padding(NativeDesign.space3)
        .nativeFloatingCard(radius: NativeDesign.radiusMedium, shadow: false)
    }
}
