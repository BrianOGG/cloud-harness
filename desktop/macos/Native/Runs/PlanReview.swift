import SwiftUI

/// The compact strip above the composer for a finished plan.
struct PlanReviewCard: View {
    let runs: RunsStore
    let plan: RunDetail
    @State private var reviewing = false

    private var text: String { plan.finalAnswer ?? "" }
    private var busy: Bool { runs.busy.contains("plan:" + plan.id) }

    var body: some View {
        RunsCard(tint: .accentColor) {
            HStack(spacing: 10) {
                Image(systemName: "list.bullet.clipboard").foregroundStyle(.tint)
                VStack(alignment: .leading, spacing: 2) {
                    Text("计划待评审").font(.callout.weight(.medium))
                    Text(text.isEmpty ? "计划尚未生成" : "批准后按上方计划实施").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button("查看完整计划") { reviewing = true }
                    .disabled(text.isEmpty).keyboardShortcut("p", modifiers: [.command, .shift]).help("评审实施计划（⇧⌘P）")
                Button("批准并实施") { Task { await runs.implement(plan) } }
                    .buttonStyle(.borderedProminent).disabled(busy || text.isEmpty)
            }
        }
        .sheet(isPresented: $reviewing) { PlanReviewSheet(runs: runs, plan: plan) }
    }
}

/// The full plan with room to approve it or ask for a revision.
struct PlanReviewSheet: View {
    let runs: RunsStore
    let plan: RunDetail
    @Environment(\.dismiss) private var dismiss
    @State private var feedback = ""
    @Environment(\.workspaceWindowSize) private var window
    @FocusState private var writing: Bool

    private var text: String { plan.finalAnswer ?? "" }
    private var busy: Bool { runs.busy.contains("plan:" + plan.id) }
    private var latest: Bool { runs.latestRoot?.id == plan.id }
    /// Only the latest finished plan can be implemented or revised while nothing else is running.
    private var canAct: Bool { plan.planMode == true && plan.status == "COMPLETED" && runs.activeRoot == nil && !text.isEmpty }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text("评审实施计划").font(.title3.weight(.semibold))
                Text("批准后将按当前计划实施；提出修改会生成一份新的只读计划，当前草稿不会被消耗。")
                    .font(.callout).foregroundStyle(.secondary)
                if !latest {
                    Label("这不是最新的计划。提出修改时会引用这份计划的原文。", systemImage: "clock.arrow.circlepath")
                        .font(.callout).foregroundStyle(.orange)
                }
            }
            .padding(16)
            Divider()
            ScrollView {
                MarkdownText(text.isEmpty ? "计划尚未生成。" : text).padding(16)
            }
            .background(Color(nsColor: .textBackgroundColor))
            Divider()
            VStack(alignment: .leading, spacing: 6) {
                Text("修改意见").font(.callout.weight(.medium))
                TextEditor(text: $feedback)
                    .font(.body).focused($writing).frame(height: window.height < 500 ? 46 : 84)
                    .scrollContentBackground(.hidden).padding(6)
                    .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
                    .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(.separator) }
                    .overlay(alignment: .topLeading) {
                        if feedback.isEmpty {
                            Text("指出需要调整的步骤、风险或验收标准…").foregroundStyle(.tertiary)
                                .padding(.horizontal, 11).padding(.vertical, 6).allowsHitTesting(false)
                        }
                    }
                    .disabled(busy)
            }
            .padding(16)
            Divider()
            HStack {
                Button("拷贝计划", systemImage: "doc.on.doc") { RunsFormat.copy(text) }.disabled(text.isEmpty)
                Spacer()
                Button("关闭") { dismiss() }.keyboardShortcut(.cancelAction)
                Button(busy ? "提交中…" : "请求修改") {
                    Task { if await runs.revise(plan, feedback: feedback) { dismiss() } }
                }
                .disabled(busy || !canAct || feedback.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                Button("批准并实施") {
                    dismiss()
                    Task { await runs.implement(plan) }
                }
                .buttonStyle(.borderedProminent).keyboardShortcut(.return, modifiers: .command)
                .disabled(busy || !canAct || !latest).help("批准并实施（⌘↩）")
            }
            .padding(12)
        }
        .workspaceSheet(width: 760, height: 680)
    }
}
