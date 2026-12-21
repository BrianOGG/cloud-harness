import SwiftUI

struct Command: Identifiable {
    let id: String
    let title: String
    let symbol: String
    var keys = ""
    let run: () -> Void
}

/// Cmd+K: every action and conversation, reachable without leaving the keyboard.
struct Palette: View {
    let api: CloudAPI
    let commands: [Command]
    let open: (Conversation) -> Void
    let close: () -> Void
    @State private var query = ""
    @State private var index = 0
    @State private var rows: [Conversation] = []
    @State private var shown = false
    @FocusState private var focused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var results: [Command] {
        let text = query.trimmingCharacters(in: .whitespaces)
        let chats = rows.map { row in
            Command(id: row.id, title: row.label, symbol: row.latestRunStatus == "WAITING" ? "tray.full" : "bubble.left") {
                open(row)
            }
        }
        guard !text.isEmpty else { return commands + chats.prefix(5) }
        return (commands + chats).filter { $0.title.localizedCaseInsensitiveContains(text) }
    }

    var body: some View {
        let items = results
        ZStack(alignment: .top) {
            Color.black.opacity(shown ? 0.24 : 0).ignoresSafeArea()
                .onTapGesture(perform: close)
                .accessibilityLabel("关闭命令面板").accessibilityAddTraits(.isButton)
            VStack(spacing: 0) {
                HStack(spacing: 12) {
                    Image(systemName: "command").font(.body.weight(.semibold)).foregroundStyle(Color.cloudBlue)
                        .accessibilityHidden(true)
                    TextField("搜索操作或对话", text: $query)
                        .font(.title3).focused($focused).submitLabel(.go)
                        .autocorrectionDisabled().textInputAutocapitalization(.never)
                        .onSubmit { pick(items) }
                        .onKeyPress(.downArrow) { move(1, items.count) }
                        .onKeyPress(.upArrow) { move(-1, items.count) }
                        .onKeyPress(.escape) { close(); return .handled }
                }
                .padding(.horizontal, 20).frame(minHeight: 60)
                if !items.isEmpty {
                    Divider()
                    ScrollViewReader { proxy in
                        ScrollView {
                            VStack(spacing: 2) {
                                ForEach(Array(items.enumerated()), id: \.element.id) { offset, item in
                                    row(item, selected: offset == index).id(item.id)
                                }
                            }
                            .padding(8)
                        }
                        .frame(maxHeight: 380)
                        .onChange(of: index) { _, next in
                            if items.indices.contains(next) { proxy.scrollTo(items[next].id) }
                        }
                    }
                }
            }
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 26))
            .overlay { RoundedRectangle(cornerRadius: 26).strokeBorder(Color.primary.opacity(0.08)) }
            .shadow(color: .black.opacity(0.18), radius: 40, y: 18)
            .frame(maxWidth: 580)
            .padding(.horizontal, 16).padding(.top, 72)
            .scaleEffect(shown || reduceMotion ? 1 : 0.96, anchor: .top)
            .opacity(shown ? 1 : 0)
        }
        .onChange(of: query) { index = 0 }
        .task {
            focused = true
            withAnimation(reduceMotion ? nil : .snappy(duration: 0.22)) { shown = true }
            rows = ((try? await api.get("sessions")) ?? []).filter { $0.archivedAt == nil && $0.bot != true }
                .sorted { $0.updatedAt > $1.updatedAt }
        }
        .accessibilityAddTraits(.isModal)
    }

    private func row(_ item: Command, selected: Bool) -> some View {
        Button {
            close()
            item.run()
        } label: {
            HStack(spacing: 12) {
                Image(systemName: item.symbol).font(.body.weight(.medium))
                    .foregroundStyle(selected ? Color.cloudPaper : Color.cloudBlue)
                    .frame(width: 32, height: 32)
                    .background(selected ? Color.cloudBlue : Color.cloudBlue.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
                    .accessibilityHidden(true)
                Text(verbatim: item.title).lineLimit(1)
                Spacer(minLength: 0)
                if !item.keys.isEmpty {
                    Text(verbatim: item.keys).font(.footnote.monospaced()).foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 10).frame(minHeight: 48)
            .background(selected ? Color.primary.opacity(0.07) : .clear, in: RoundedRectangle(cornerRadius: 14))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func move(_ step: Int, _ count: Int) -> KeyPress.Result {
        if count > 0 { index = (index + step + count) % count }
        return .handled
    }

    private func pick(_ items: [Command]) {
        guard items.indices.contains(index) else { return }
        close()
        items[index].run()
    }
}
