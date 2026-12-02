import OutpostTransport
import SwiftUI

/// Debug-only: drives the transport end to end against a dev relay. Replaced by the shell in slice 4.
struct TransportCheckView: View {
    let transport: Transport
    @State private var server = "http://127.0.0.1:18080"
    @State private var hosts: [RelayHost] = []
    @State private var results: [String: Result] = [:]
    @State private var pinned: [PinnedHost] = []
    @State private var status = ""

    enum Result: Equatable {
        case connecting
        case ready(hostname: String, scopes: String)
        case failed(CloseReason)
    }

    var body: some View {
        NavigationStack {
            List {
                Section("Relay") {
                    TextField("Server", text: $server)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                        .onSubmit { Task { await refresh() } }
                    Button("Refresh machines") { Task { await refresh() } }
                    if !status.isEmpty { Text(status).font(.footnote).foregroundStyle(.secondary) }
                }
                Section("This device") {
                    LabeledContent("Client id", value: transport.identity.clientId).font(.footnote.monospaced())
                    LabeledContent("Pinned machines", value: "\(pinned.count)")
                }
                ForEach(hosts, id: \.hostId) { host in
                    Section(host.name ?? host.hostId) {
                        LabeledContent("Relay says", value: host.dialableKey == nil ? "offline" : "online")
                        LabeledContent("Pin", value: pinned.contains { $0.hostId == host.hostId } ? "KK next time" : "none, IK next time")
                        row(results[host.hostId])
                        Button("Connect") { Task { await connect(host.hostId) } }
                        if results[host.hostId] == .failed(.known(.hostKeyChanged)) {
                            Button("I reinstalled it, connect anyway", role: .destructive) {
                                Task { await connect(host.hostId, acceptingNewKey: true) }
                            }
                        }
                    }
                }
            }
            .navigationTitle("Transport check")
            .task { await refresh() }
            .task(id: transport.server) {
                for await hostId in transport.manager.back {
                    await connect(hostId)
                }
            }
        }
    }

    @ViewBuilder private func row(_ result: Result?) -> some View {
        switch result {
        case .connecting:
            ProgressView().frame(maxWidth: .infinity, alignment: .leading)
        case .ready(let hostname, let scopes):
            Label("Encrypted channel to \(hostname)", systemImage: "checkmark.circle").foregroundStyle(.green)
            Text("Scopes: \(scopes)").font(.footnote.monospaced())
        case .failed(let reason):
            Label(reason.message, systemImage: "xmark.octagon").foregroundStyle(.red)
            Text("Reason code: \(reason.code)").font(.footnote.monospaced()).foregroundStyle(.secondary)
        case nil:
            EmptyView()
        }
    }

    private func refresh() async {
        guard let url = URL(string: server) else { status = "Not a URL."; return }
        transport.use(server: url)
        do {
            guard try await RelayAPI.config(server: url).dev else {
                status = "Only dev relays are supported until sign-in is built."
                return
            }
            hosts = try await transport.manager.fetchHosts()
            status = "\(hosts.count) machine\(hosts.count == 1 ? "" : "s") listed."
            pinned = await transport.pins.all
            for host in hosts where host.dialableKey != nil && results[host.hostId] == nil {
                await connect(host.hostId)
            }
        } catch {
            status = "Failed: \(error)"
        }
    }

    private func connect(_ hostId: String, acceptingNewKey: Bool = false) async {
        results[hostId] = .connecting
        do {
            let manager = transport.manager
            let conn = acceptingNewKey ? try await manager.acceptNewKey(hostId) : try await manager.connect(hostId)
            let info = try await conn.call("host.info", nil, timeout: .seconds(30))
            let scopes: String = if case .array(let items)? = info["scopes"] {
                items.compactMap(\.stringValue).joined(separator: ", ")
            } else { "?" }
            results[hostId] = .ready(hostname: info["host"]?["hostname"]?.stringValue ?? hostId, scopes: scopes)
        } catch let closed as ChannelClosed {
            results[hostId] = .failed(closed.reason)
            if !closed.reason.isFinal { await transport.manager.recover(hostId) }
        } catch let error as RpcError {
            results[hostId] = .failed(.error(error.message))
        } catch {
            results[hostId] = .failed(.error(String(describing: error)))
        }
        pinned = await transport.pins.all
    }
}

