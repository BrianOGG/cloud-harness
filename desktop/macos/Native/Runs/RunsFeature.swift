import AppKit
import SwiftUI

/// Hooks the shell consults when present; declared here so the Runs area owns them.
extension NativeRegistry {
    /// Replaces the plain approval strip above the composer.
    static var approvalView: ((WorkspaceStore, RunView) -> AnyView)?
    /// Extra controls in the composer's option row.
    static var composerControls: [(WorkspaceStore) -> AnyView] = []
    /// Replaces the plain transcript row.
    static var transcriptRow: ((WorkspaceStore, SessionMessage, [SessionMessage]) -> AnyView)?
}

/// Phase 2: plan review, approvals, follow-ups and run details.
@MainActor
enum RunsFeature {
    private static var registered = false

    static func register() {
        guard !registered else { return }
        registered = true
        NativeRegistry.inspector = { AnyView(RunInspector(store: $0, runs: RunsStore.of($0))) }
        NativeRegistry.composerAccessories.append { AnyView(RunsAccessories(store: $0, runs: RunsStore.of($0))) }
        NativeRegistry.composerControls.append { AnyView(ReasoningControl(store: $0, runs: RunsStore.of($0))) }
        NativeRegistry.toolbarItems.append { AnyView(RunsToolbarMenu(store: $0, runs: RunsStore.of($0))) }
        NativeRegistry.blockedRunActions.append { store, run in AnyView(BudgetResumeAction(runs: RunsStore.of(store), run: run)) }
        NativeRegistry.blockedRunActions.append { store, run in AnyView(ReconcileAction(runs: RunsStore.of(store), run: run)) }
        NativeRegistry.approvalView = { store, run in AnyView(ApprovalRequestView(store: store, runs: RunsStore.of(store), run: run)) }
        NativeRegistry.transcriptRow = { store, message, turn in
            AnyView(TranscriptRow(runs: RunsStore.of(store), message: message, sameRun: turn))
        }
    }
}

enum RunsFormat {
    static func shortId(_ id: String) -> String { id.count > 8 ? String(id.suffix(8)) : id }

    static func count(_ value: Int) -> String { value.formatted(.number.grouping(.automatic).locale(Locale(identifier: "en_US"))) }

    static func usd(_ amount: Double) -> String { String(format: amount > 0 && amount < 0.01 ? "$%.4f" : "$%.2f", amount) }

    static func percent(_ ratio: Double) -> String {
        let value = min(100, max(0, ratio * 100))
        return value == 0 || value == 100 ? "\(Int(value))%" : String(format: "%.1f%%", value)
    }

    static func tokens(_ value: Int) -> String {
        guard value >= 10_000 else { return String(value) }
        let wan = Double(value) / 10_000
        return (wan == wan.rounded() ? String(Int(wan)) : String(format: wan >= 100 ? "%.0f" : "%.1f", wan)) + " 万"
    }

    static func parseTokens(_ text: String) -> Int? {
        var compact = text.trimmingCharacters(in: .whitespaces).replacingOccurrences(of: ",", with: "").replacingOccurrences(of: " ", with: "")
        let wan = compact.hasSuffix("万")
        if wan { compact.removeLast() }
        // Decimal keeps "1.13 万" exact; Double would land just below 11300.
        guard !compact.isEmpty, compact.allSatisfy({ $0.isASCII && ($0.isNumber || $0 == ".") }),
              compact.filter({ $0 == "." }).count <= 1, compact != ".",
              let number = Decimal(string: compact, locale: Locale(identifier: "en_US_POSIX")) else { return nil }
        let value = NSDecimalNumber(decimal: number * (wan ? 10_000 : 1))
        guard value.doubleValue <= 1e15, value.decimalValue == Decimal(value.intValue) else { return nil }
        return value.intValue
    }

    static func seconds(_ seconds: Int) -> String {
        if seconds < 60 { return "\(seconds) 秒" }
        let minutes = seconds / 60
        if minutes < 60 { return "\(minutes) 分钟" }
        return minutes % 60 == 0 ? "\(minutes / 60) 小时" : "\(minutes / 60) 小时 \(minutes % 60) 分钟"
    }

    static func status(_ run: RunDetail) -> (label: String, symbol: String, tint: Color) {
        switch run.status {
        case "RUNNING": return ("运行中", "circle.dotted", .accentColor)
        case "WAITING":
            switch run.waitReason {
            case "APPROVAL": return ("等待批准", "shield.lefthalf.filled", .orange)
            case "USER": return ("等待回答", "questionmark.bubble", .orange)
            case "BUDGET": return ("预算已用完", "gauge.with.dots.needle.67percent", .orange)
            default: return ("等待处理", "pause.circle", .orange)
            }
        case "COMPLETED": return ("已完成", "checkmark.circle.fill", .green)
        case "FAILED": return ("失败", "xmark.octagon.fill", .red)
        case "CANCELLED", "CANCELED": return ("已停止", "stop.circle", .secondary)
        default: return (run.status, "circle", .secondary)
        }
    }

    static func callStatus(_ status: String) -> (symbol: String, tint: Color) {
        switch status.lowercased() {
        case "completed", "succeeded", "ok", "done": return ("checkmark.circle.fill", .green)
        case "failed", "error", "denied", "rejected": return ("xmark.circle.fill", .red)
        case "running", "started", "executing": return ("circle.dotted", .accentColor)
        case "pending", "waiting", "awaiting_approval": return ("clock", .orange)
        default: return ("circle", .secondary)
        }
    }

    static func fileStatus(_ status: String) -> (label: String, tint: Color) {
        switch status {
        case "A": return ("新增", .green)
        case "D": return ("删除", .red)
        case "M": return ("修改", .orange)
        case "T": return ("类型", .purple)
        default: return (status, .secondary)
        }
    }

    @discardableResult
    static func copy(_ text: String) -> Bool {
        NSPasteboard.general.clearContents()
        return NSPasteboard.general.setString(text, forType: .string)
    }
}

/// A grouped card on system material, used by every composer accessory.
struct RunsCard<Content: View>: View {
    var tint: Color? = nil
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) { content }
            .padding(NativeDesign.space3)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous)
                    .strokeBorder(tint.map { AnyShapeStyle($0.opacity(0.22)) } ?? AnyShapeStyle(NativeDesign.hairline.opacity(0.55)), lineWidth: 0.5)
            }
    }
}
