import SwiftUI

struct ConnectView: View {
    @Environment(AppState.self) private var state
    @State private var address = ""
    @State private var token = ""
    @State private var busy = false
    @State private var error: String?
    @State private var confirmCleartext = false
    @FocusState private var focus: Field?

    private enum Field { case address, token }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(spacing: 10) {
                        Image("Logo")
                            .resizable()
                            .frame(width: 72, height: 72)
                            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                        Text("Cloud Harness").font(.title2.weight(.semibold))
                        Text("连接一台正在运行 cloud-harness serve 的主机")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 12)
                    .listRowBackground(Color.clear)
                }
                Section {
                    TextField("主机地址", text: $address, prompt: Text(verbatim: "http://192.168.1.10:19421"))
                        .keyboardType(.URL)
                        .textContentType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focus, equals: .address)
                        .submitLabel(.next)
                        .onSubmit { focus = .token }
                        .accessibilityIdentifier("host-address")
                    SecureField("HTTP token", text: $token)
                        .textContentType(.password)
                        .focused($focus, equals: .token)
                        .submitLabel(.go)
                        .onSubmit(connect)
                        .accessibilityIdentifier("host-token")
                } header: {
                    Text("主机")
                } footer: {
                    Text("主机需用 --addr 监听手机可达的地址，并通过 --http-token 设置至少 16 个字符的凭据。凭据保存在本机钥匙串。局域网外的地址默认使用 HTTPS。")
                }
                if let error {
                    Section { Text(error).foregroundStyle(.red).accessibilityIdentifier("connect-error") }
                }
                Section {
                    Button(action: connect) {
                        HStack {
                            Spacer()
                            if busy { ProgressView().padding(.trailing, 6) }
                            Text(busy ? "正在验证…" : "连接").fontWeight(.semibold)
                            Spacer()
                        }
                    }
                    .disabled(busy || address.trimmingCharacters(in: .whitespaces).isEmpty)
                    .accessibilityIdentifier("connect")
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .onAppear(perform: restore)
            .confirmationDialog("凭据将以明文发送", isPresented: $confirmCleartext, titleVisibility: .visible) {
                Button("仍然用 HTTP 连接", role: .destructive) { connect(allowCleartext: true) }
                Button("取消", role: .cancel) {}
            } message: {
                Text("这个地址不在本机或局域网内，用 HTTP 连接时，途经网络可以读到 HTTP token。建议改用 https:// 地址。")
            }
        }
    }

    private func restore() {
        if address.isEmpty { address = state.savedAddress }
        if error == nil { error = state.notice }
    }

    private func connect() { connect(allowCleartext: false) }

    private func connect(allowCleartext: Bool) {
        guard !busy else { return }
        if !allowCleartext, !token.isEmpty, let url = HostConfig.normalize(address), HostConfig.sendsTokenInClear(url) {
            confirmCleartext = true
            return
        }
        busy = true
        error = nil
        Task {
            do { try await state.connect(address: address, token: token) }
            catch { self.error = errorText(error) }
            busy = false
        }
    }
}
