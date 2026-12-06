import SwiftUI

struct WorkspacePicker: View {
    let client: APIClient
    let onSelect: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var roots: WorkspaceRoots?
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                if let error { Text(error).foregroundStyle(.red) }
                if let roots {
                    let recent = roots.recent.filter(\.exists)
                    if !recent.isEmpty {
                        Section("最近使用") {
                            ForEach(recent, id: \.path) { item in
                                Button { choose(item.path) } label: { PathLabel(path: item.path) }
                            }
                        }
                    }
                    Section("浏览") {
                        ForEach(roots.roots, id: \.path) { root in
                            NavigationLink(value: root.path) { PathLabel(path: root.path) }
                        }
                    }
                } else if error == nil {
                    ProgressView()
                }
            }
            .navigationTitle("选择工作区")
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: String.self) { path in
                WorkspaceDirectory(client: client, path: path, choose: choose)
            }
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } } }
            .task {
                do { roots = try await client.workspaceRoots() }
                catch { self.error = errorText(error) }
            }
        }
    }

    private func choose(_ path: String) {
        dismiss()
        onSelect(path)
    }
}

private struct PathLabel: View {
    let path: String

    var body: some View {
        Label {
            VStack(alignment: .leading, spacing: 2) {
                Text((path as NSString).lastPathComponent).foregroundStyle(.primary)
                Text(path).font(.footnote).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head)
            }
        } icon: {
            Image(systemName: "folder")
        }
    }
}

private struct WorkspaceDirectory: View {
    let client: APIClient
    let path: String
    let choose: (String) -> Void
    @State private var listing: WorkspaceDirs?
    @State private var error: String?

    var body: some View {
        List {
            if let error { Text(error).foregroundStyle(.red) }
            if let listing {
                let entries = listing.entries.filter { !$0.hidden }
                ForEach(entries) { entry in
                    NavigationLink(value: entry.path) {
                        Label(entry.name, systemImage: entry.git ? "arrow.triangle.branch" : "folder")
                    }
                }
                if entries.isEmpty { Text("没有子目录").foregroundStyle(.secondary) }
                if listing.truncated { Text("目录过多，仅显示一部分。").font(.footnote).foregroundStyle(.secondary) }
            } else if error == nil {
                ProgressView()
            }
        }
        .navigationTitle((path as NSString).lastPathComponent)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("使用此目录") { choose(path) }.disabled(listing?.selectable != true)
            }
        }
        .task {
            do { listing = try await client.workspaceDirs(path: path) }
            catch { self.error = errorText(error) }
        }
    }
}
