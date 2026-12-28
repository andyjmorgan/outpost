import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Debug-only: every Machines state that is hard to reach live, drawn from fixed data.
struct MachinesGallery: View {
    let app: AppModel
    @State private var sheet: Sheet?
    @Environment(\.op) private var c

    enum Sheet: String, Identifiable {
        case add, rename, remove, trust, update, importing, importEmpty, importRefused
        var id: String { rawValue }
    }

    var body: some View {
        PageScroll {
            label("list · online and offline")
            MachineList(app: nil, hosts: Self.hosts, failed: false, regular: false, names: Self.names, open: { _ in }, add: {})
            label("list · loading")
            MachineList(app: nil, hosts: nil, failed: false, regular: false, open: { _ in }, add: {})
            label("list · could not load, rows kept")
            MachineList(app: nil, hosts: [Self.hosts[1]], failed: true, regular: false, names: Self.names, open: { _ in }, add: {})
            label("list · empty")
            MachineList(app: nil, hosts: [], failed: false, regular: false, open: { _ in }, add: { sheet = .add })

            label("performance · live, tap a header")
            PerformanceSection(status: .live, readings: Self.readings)
            label("performance · waiting, history only")
            PerformanceSection(status: .waiting, readings: Array(Self.readings.prefix(40)))
            label("performance · offline")
            PerformanceSection(status: .offline, readings: [])
            label("performance · agent too old")
            PerformanceSection(status: .unavailable, readings: [])

            label("software · update available")
            SoftwareList(items: Self.software(latest: true), busy: nil, canUpdate: true) { _ in }
            label("software · updating Codex")
            SoftwareList(items: Self.software(latest: true), busy: "codex", canUpdate: true) { _ in }
            label("software · view only")
            SoftwareList(items: Self.software(latest: true), busy: nil, canUpdate: false) { _ in }
            label("software · update CLIs when idle, one failed")
            SoftwareList(items: Self.software(latest: true).map { var i = $0; if i.kind == .claude { i.failed = "2.1.310" }; return i },
                         busy: nil, canUpdate: true, autoUpdate: true) { _ in }
            label("software · update CLIs when idle, view only")
            SoftwareList(items: Self.software(latest: false), busy: nil, canUpdate: false, autoUpdate: false) { _ in }
            label("software · up to date")
            SoftwareList(items: Self.software(latest: false), busy: nil, canUpdate: true) { _ in }
            label("software · update Outpost")
            SoftwareList(items: Self.software(latest: false), busy: nil, canUpdate: true, hostUpdate: { sheet = .update }) { _ in }
            label("software · updating Outpost")
            SoftwareList(items: Self.software(latest: false), busy: "host", canUpdate: true, hostUpdate: {}) { _ in }
            label("software · Outpost view only")
            SoftwareList(items: Self.software(latest: false), busy: nil, canUpdate: false, hostUpdate: {}) { _ in }

            label("storage · one nearly full")
            StorageList(disks: Self.disks)
            label("storage · none reported")
            Text("The panel is left out.").opFont(.footnote).foregroundStyle(c.faintForeground)
            label("busiest processes")
            ProcessList(top: Self.readings.last?.top ?? [], running: 1204)

            label("callout · key changed")
            KeyChangedCallout(busy: false) { sheet = .trust }
            label("callout · not on your account")
            FinalErrorCallout(message: CloseReason.known(.notYours).message, code: "not_yours")
            label("callout · view only")
            OPCallout { Text("This device can only view this machine.").opFont(.footnote) }

            label("sheets")
            HStack(spacing: 8) {
                Button("Add") { sheet = .add }.opStyle(.outline, size: .small)
                Button("Rename") { sheet = .rename }.opStyle(.outline, size: .small)
                Button("Remove") { sheet = .remove }.opStyle(.dangerOutline, size: .small)
                Button("New key") { sheet = .trust }.opStyle(.dangerOutline, size: .small)
            }
            label("import a session · list, empty, refused")
            HStack(spacing: 8) {
                Button("Import") { sheet = .importing }.opStyle(.outline, size: .small)
                Button("None closed") { sheet = .importEmpty }.opStyle(.outline, size: .small)
                Button("Refused") { sheet = .importRefused }.opStyle(.outline, size: .small)
            }
        }
        .navigationTitle("Machines gallery")
        .gallerySearch()
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: $sheet) { sheet in
            switch sheet {
            case .add: AddMachineSheet(command: MachineText.installCommand(server: app.transport.server))
            case .rename: RenameMachineSheet(current: "garage", hostname: "pi-garage") { _ in }
            case .remove: ConfirmSheet(title: "Remove pi-garage?", message: "It needs the install command to come back.", action: "Remove") {}
            case .trust: ConfirmSheet(title: "Connect with the new key?", message: "Only if you reinstalled the agent on this machine.",
                                      action: "Connect") {}
            case .update: ConfirmSheet(title: "Update Outpost?",
                                      message: "Install the offered release and restart now. Running work is interrupted; pending approvals, plans and forms are lost.",
                                      action: "Update", height: 200) {}
            case .importing: ImportSessionSheet(model: Self.importModel(Self.importable)) { _ in }
            case .importEmpty: ImportSessionSheet(model: Self.importModel([])) { _ in }
            case .importRefused: ImportSessionSheet(model: Self.importModel(Self.importable, refuse: true)) { _ in }
            }
        }
    }

    private func label(_ text: String) -> some View {
        GalleryLabel(text).padding(.top, 8)
    }

    static let importable: [ImportableSession] = [
        ImportableSession(nativeId: "a1", title: "Fix the flaky relay test", cwd: "/Users/me/src/outpost", branch: "main",
                          updatedAt: Self.ago(-600), cwdMissing: false),
        ImportableSession(nativeId: "b2", profile: "work", title: "Draft the release notes for the next agent build and the desktop app",
                          cwd: "/Users/me/src/outpost/site", updatedAt: Self.ago(-86_400 * 2), cwdMissing: false),
        ImportableSession(nativeId: "c3", title: "", cwd: "/Users/me/old/prototype", updatedAt: Self.ago(-86_400 * 40),
                          cwdMissing: true),
    ]

    private static func ago(_ seconds: TimeInterval) -> String {
        Date().addingTimeInterval(seconds).formatted(.iso8601)
    }

    static func importModel(_ sessions: [ImportableSession], refuse: Bool = false) -> ImportSessionModel {
        let tool = ToolVersion(version: "1.0", permissionModes: [.ask])
        let host = HostHelloParams(deviceId: "a", instanceId: "i", startedAt: "", hostname: "studio-mac", os: "darwin", arch: "arm64",
                                   user: "me", home: "/Users/me", agentVersion: "v0.1.80", protocol: 1, capabilities: ["sessions.importable"],
                                   codex: tool, claude: tool, antigravity: tool, grok: tool, pi: tool)
        let model = ImportSessionModel(machine: "studio-mac", host: host, pi: true, backend: .init(
            list: { _ in
                try await Task.sleep(for: .milliseconds(400))
                return SessionsImportableResult(sessions: sessions, live: sessions.isEmpty ? 0 : 2)
            },
            send: { _ in
                try await Task.sleep(for: .milliseconds(600))
                if refuse { throw OutpostTransport.RpcError(code: 409, message: "That conversation is open in another process.") }
            },
            defaultMode: { "full-access" }))
        model.pick(.claude)
        return model
    }

    static let names = ["a": "studio-mac", "b": "pi-garage", "c": "a-machine-with-a-very-long-name-that-truncates"]

    static let hosts: [RelayHost] = {
        let json = """
        [{"hostId":"a","name":"studio-mac","os":"darwin","arch":"arm64","agentVersion":"v0.1.412","enrolledAt":"2026-11-01T10:00:00Z","online":true},
         {"hostId":"b","name":"pi-garage","os":"linux","arch":"arm64","agentVersion":"v0.1.398","enrolledAt":"2025-01-01T10:00:00Z","online":false},
         {"hostId":"c","os":"freebsd","arch":"riscv64","enrolledAt":"2026-12-01T10:00:00Z","online":false}]
        """
        return (try? JSONDecoder().decode([RelayHost].self, from: Data(json.utf8))) ?? []
    }()

    static func software(latest: Bool) -> [SoftwareItem] {
        [SoftwareItem(kind: .claude, version: "2.1.300", latest: latest ? "2.1.310" : nil),
         SoftwareItem(kind: .codex, version: "0.172.0", latest: latest ? "0.173.0" : nil),
         SoftwareItem(kind: .opencode, version: "1.19.6", latest: latest ? "1.19.7" : nil),
         SoftwareItem(kind: .pi, version: "1.9.1", latest: latest ? "1.9.2" : nil),
         SoftwareItem(kind: .agent, version: "v0.1.412")]
    }

    static let gib = 1_073_741_824.0

    static let disks = [
        MetricsReading.Disk(mount: "/", fs: "ext4", total: 935 * gib, used: 523 * gib),
        MetricsReading.Disk(mount: "/mnt/backups/very/long/mount/point", fs: "xfs", total: 1.9 * gib, used: 1.8 * gib),
        MetricsReading.Disk(mount: "/boot", fs: "vfat", total: 1 * gib, used: 0.01 * gib),
    ]

    /// Five minutes of made-up samples, 3 s apart, with one gap where the agent restarted.
    static let readings: [MetricsReading] = {
        let end = Date().timeIntervalSince1970
        var rx = 1e9, tx = 5e8
        return (0..<100).map { i -> MetricsReading in
            let t = end - Double(99 - i) * 3
            let phase = Double(i) / 8
            let busy = 40 + 35 * sin(phase) + (i == 70 ? 40 : 0)
            rx += 30_000 + 25_000 * sin(phase * 1.3) + (i == 50 ? 900_000 : 0)
            tx += 300_000 + 200_000 * cos(phase)
            let gap = i == 30
            let at = ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: t))
            return MetricsReading([
                "at": .string(at),
                "cpu": gap ? ["idle": 0] : ["idle": .number(100 - busy), "user": .number(busy * 0.8), "system": .number(busy * 0.2), "iowait": 0,
                                            "cores": .array((0..<20).map { .number(100 - min(100, busy + Double($0 % 5) * 8)) })],
                "memory": ["total": .number(62.6 * gib), "used": .number((19 + 2 * sin(phase / 3)) * gib), "cached": .number(40 * gib),
                           "buffers": .number(4.8 * gib), "swapTotal": .number(8 * gib), "swapUsed": .number(3.6 * gib)],
                "load": [.number(26 + 4 * sin(phase)), .number(14.17), .number(7.15)],
                "processes": 1204,
                "net": [["iface": "eth0", "rxBytes": .number(rx), "txBytes": .number(tx)], ["iface": "docker0", "rxBytes": 1, "txBytes": 1]],
                "disks": .array(disks.map { ["mount": .string($0.mount), "fs": .string($0.fs), "total": .number($0.total), "used": .number($0.used)] }),
                "top": [
                    ["pid": 1, "name": "node", "user": "dev", "cpu": 519, "rss": .number(662 * 1_048_576)],
                    ["pid": 2, "name": "claude", "user": "dev", "cpu": 88, "rss": .number(1.7 * gib)],
                    ["pid": 3, "name": "kernel_task", "user": "root", "cpu": .number(12.4), "rss": 0],
                    ["pid": 4, "name": "WindowServer", "user": "_windowserver", "cpu": 9, "rss": .number(89.2 * 1_048_576)],
                    ["pid": 5, "name": "a-process-with-a-really-long-name-indeed", "user": "dev", "cpu": 3, "rss": 512],
                    ["pid": 6, "name": "codex", "user": "dev", "cpu": 2, "rss": 4096],
                    ["pid": 7, "name": "sshd", "user": "root", "cpu": .number(0.1), "rss": 2048],
                ],
            ])
        }
    }()
}
