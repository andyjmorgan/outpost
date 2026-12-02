import OutpostTransport
import SwiftUI

/// Debug-only: proves the transport end to end against a dev relay. Replaced by the shell in slice 4.
struct TransportCheckView: View {
    @State private var server = "http://127.0.0.1:18080"
    @State private var rows: [Row] = []
    @State private var status = ""
    @State private var running = false
    private let identity = Identity()

    struct Row: Identifiable {
        let id: String
        var lines: [String]
        var ok: Bool?
    }

    var body: some View {
        NavigationStack {
            List {
                Section("Relay") {
                    TextField("Server", text: $server)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                    Button(running ? "Connecting…" : "Connect to every machine") { Task { await run() } }
                        .disabled(running)
                    if !status.isEmpty { Text(status).font(.footnote).foregroundStyle(.secondary) }
                }
                Section("This device") {
                    LabeledContent("Client id", value: identity.clientId).font(.footnote.monospaced())
                }
                ForEach(rows) { row in
                    Section(row.id) {
                        ForEach(row.lines, id: \.self) { Text($0).font(.footnote.monospaced()) }
                        if let ok = row.ok {
                            Label(ok ? "Encrypted channel works" : "Failed", systemImage: ok ? "checkmark.circle" : "xmark.octagon")
                                .foregroundStyle(ok ? .green : .red)
                        }
                    }
                }
            }
            .navigationTitle("Transport check")
        }
    }

    private func run() async {
        running = true
        defer { running = false }
        rows = []
        guard let url = URL(string: server) else { status = "Not a URL."; return }
        do {
            let config = try await RelayAPI.config(server: url)
            guard config.dev else { status = "Only dev relays are supported until sign-in is built."; return }
            let api = RelayAPI(server: url, accessToken: { "dev" })
            let hosts = try await api.hosts()
            status = "\(hosts.count) machine\(hosts.count == 1 ? "" : "s") listed."
            for host in hosts {
                rows.append(Row(id: host.name ?? host.hostId, lines: []))
                await check(host, api: api, server: url, index: rows.count - 1)
            }
        } catch {
            status = "Failed: \(error)"
        }
    }

    private func check(_ host: RelayHost, api: RelayAPI, server: URL, index: Int) async {
        func log(_ line: String) { rows[index].lines.append(line) }
        guard let key = host.dialableKey else {
            log(CloseReason.known(.hostOffline).message)
            rows[index].ok = false
            return
        }
        do {
            let channel = try await HostChannel.open(
                server: server, hostId: host.hostId, hostKey: key,
                identity: identity, pattern: .ik, ticket: try await api.ticket()
            )
            log("IK handshake done")
            let auth = try await channel.call("auth.token", .object(["idToken": .string(identity.keyNonce)]))
            log("auth.token scopes: \(auth["scopes"].map(describe) ?? "?")")
            let info = try await channel.call("host.info")
            log("hostname: \(info["host"]?["hostname"]?.stringValue ?? "?")")
            log("agent: \(info["host"]?["agentVersion"]?.stringValue ?? "?")")
            await channel.close()

            let kk = try await HostChannel.open(
                server: server, hostId: host.hostId, hostKey: key,
                identity: identity, pattern: .kk, ticket: try await api.ticket()
            )
            let again = try await kk.call("host.info")
            log("KK host.info scopes: \(again["scopes"].map(describe) ?? "?")")
            await kk.close()
            rows[index].ok = true
        } catch let closed as ChannelClosed {
            log("\(closed.reason.code): \(closed.reason.message)")
            rows[index].ok = false
        } catch {
            log("\(error)")
            rows[index].ok = false
        }
    }

    private func describe(_ value: JSONValue) -> String {
        if case .array(let items) = value { return items.compactMap(\.stringValue).joined(separator: ", ") }
        return "\(value)"
    }
}
