import SwiftUI

struct NativeChoice<Value: Hashable>: View {
    let title: String
    let options: [(id: Value, label: String)]
    @Binding var selection: Value
    var showsTitle = true
    var compact = false
    var symbol: String?
    var display: String?
    var keywords: (Value) -> String? = { _ in nil }
    var detail: (Value) -> String? = { _ in nil }
    @State private var showing = false
    @State private var hovered = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let label = display ?? options.first { $0.id == selection }?.label ?? String(describing: selection)
        HStack(spacing: 6) {
            if showsTitle {
                Text(title).fixedSize()
                if !compact { Spacer(minLength: 4) }
            }
            Button { showing.toggle() } label: {
                HStack(spacing: 6) {
                    if let symbol {
                        Image(systemName: symbol).frame(width: 14)
                    } else {
                        Text(label).lineLimit(1).truncationMode(.middle)
                        if !showsTitle && !compact { Spacer(minLength: 0) }
                        Image(systemName: "chevron.down")
                            .font(.system(size: 10, weight: .medium))
                            .foregroundStyle(.secondary)
                            .rotationEffect(.degrees(showing ? 180 : 0))
                    }
                }
                .foregroundStyle(showing || hovered ? .primary : .secondary)
                .padding(.horizontal, 8).frame(minHeight: 28)
                .background(showing || hovered ? NativeDesign.hoverFill(colorScheme: scheme) : .clear,
                            in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(options.isEmpty)
            .onHover { hovered = $0 && enabled }
            .accessibilityLabel(title).accessibilityValue(label)
            .help(title + "：" + label)
            .popover(isPresented: $showing) {
                NativeChoiceList(options: options, selection: selection, detail: detail, keywords: keywords) { id in
                    showing = false
                    if selection != id { selection = id }
                }
            }
        }
    }

}

struct NativeChoiceList<Value: Hashable>: View {
    let options: [(id: Value, label: String)]
    let selection: Value
    var detail: (Value) -> String? = { _ in nil }
    var detailLineLimit: Int? = 1
    var keywords: (Value) -> String? = { _ in nil }
    let choose: (Value) -> Void
    @State private var query = ""
    @State private var measuredHeight: CGFloat = 324
    @State private var cursor: Value?
    @State private var hovered: Value?
    private enum Focus { case search, list }
    @FocusState private var focused: Focus?
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme

    private var searchable: Bool { options.count > 9 }
    private var menuWidth: CGFloat {
        let font = NSFont.systemFont(ofSize: 13, weight: .medium)
        let longest = options.lazy.map { ($0.label as NSString).size(withAttributes: [.font: font]).width }.max() ?? 0
        let minimum: CGFloat = options.contains { detail($0.id) != nil } ? 280 : 192
        return min(396, max(minimum, ceil(longest) + 70))
    }
    private var matches: [(id: Value, label: String)] {
        guard !query.isEmpty else { return options }
        return options.filter {
            $0.label.localizedStandardContains(query) || detail($0.id)?.localizedStandardContains(query) == true ||
                keywords($0.id)?.localizedStandardContains(query) == true
        }
    }

    var body: some View {
        let items = matches
        VStack(spacing: 2) {
            if searchable {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                    TextField("搜索", text: $query).textFieldStyle(.plain).focused($focused, equals: .search)
                        .onSubmit { commit(items) }
                    if !query.isEmpty {
                        Button("清除搜索", systemImage: "xmark.circle.fill") { query = ""; focused = .search }
                            .labelStyle(.iconOnly).buttonStyle(.plain).foregroundStyle(.secondary)
                    }
                }
                .padding(.horizontal, 10).frame(height: 32)
                Divider().padding(.horizontal, 6)
            }
            ScrollViewReader { proxy in
                Group {
                    if items.isEmpty {
                        Text("无匹配项").foregroundStyle(.secondary).frame(maxWidth: .infinity).frame(height: 52)
                    } else if items.count <= 3 {
                        VStack(spacing: 2) { rows(items) }
                            .fixedSize(horizontal: false, vertical: true)
                    } else if items.count > 9 {
                        ScrollView {
                            LazyVStack(spacing: 2) { rows(items) }
                        }.frame(height: 324)
                    } else {
                        ScrollView {
                            VStack(spacing: 2) { rows(items) }
                                .fixedSize(horizontal: false, vertical: true)
                                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: {
                                    measuredHeight = min(324, ceil($0))
                                }
                        }
                        .scrollBounceBehavior(.basedOnSize)
                        .frame(height: measuredHeight, alignment: .top)
                    }
                }
                .onAppear { proxy.scrollTo(selection, anchor: .center) }
                .onChange(of: query) { cursor = items.first?.id; hovered = nil; if let cursor { proxy.scrollTo(cursor) } }
                .onChange(of: cursor) { if let cursor { proxy.scrollTo(cursor) } }
            }
        }
        .padding(7)
        .frame(width: menuWidth)
        .fixedSize(horizontal: false, vertical: true)
        .focusable(!searchable)
        .focusEffectDisabled()
        .focused($focused, equals: .list)
        .onAppear { focused = searchable ? .search : .list }
        .onKeyPress(keys: [.upArrow, .downArrow]) { key in
            guard !items.isEmpty else { return .ignored }
            let down = key.key == .downArrow
            let index = items.firstIndex { $0.id == (cursor ?? selection) } ?? (down ? -1 : 0)
            cursor = items[(index + (down ? 1 : -1) + items.count) % items.count].id
            hovered = nil
            return .handled
        }
        .onKeyPress(.return) { commit(items); return .handled }
        .onExitCommand { dismiss() }
    }

    private func commit(_ items: [(id: Value, label: String)]) {
        if let item = items.first(where: { $0.id == (cursor ?? selection) }) ?? items.first { choose(item.id) }
    }

    private func rows(_ items: [(id: Value, label: String)]) -> some View {
        ForEach(items, id: \.id) { item in
            let selected = item.id == selection
            let subtitle = detail(item.id) ?? ""
            Button { choose(item.id) } label: {
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.label).font(.system(size: 13, weight: selected ? .medium : .regular))
                            .lineLimit(2).truncationMode(.middle)
                        if !subtitle.isEmpty {
                            Text(subtitle).font(.callout).foregroundStyle(.secondary)
                                .lineLimit(detailLineLimit).truncationMode(.middle).help(subtitle)
                        }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                    Image(systemName: "checkmark").font(.system(size: 12, weight: .semibold))
                        .opacity(selected ? 1 : 0).accessibilityHidden(true)
                }
                .padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: 32)
                .background((hovered ?? cursor) == item.id ? NativeDesign.hoverFill(colorScheme: scheme) : .clear,
                            in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(item.label.count > 40 ? item.label : "")
            .accessibilityAddTraits(selected ? .isSelected : [])
            .onHover { inside in
                if inside { hovered = item.id }
                else if hovered == item.id { hovered = nil }
            }
            .id(item.id)
        }
    }
}
