import OutpostModel
import OutpostTransport
import SwiftUI

/// Debug-only: every canvas shape drawn from fixed data, the iOS counterpart of the web's /gallery.
struct CanvasGallery: View {
    let app: AppModel
    @State private var model: SessionScreenModel?
    @State private var open: Set<String> = []
    @Environment(\.op) private var c

    var body: some View {
        ScrollView {
            if let model {
                LazyVStack(alignment: .leading, spacing: 12) {
                    Text("run · folded").opFont(.overline).foregroundStyle(c.faintForeground)
                    RunLine(items: [1, 3, 4, 6, 7, 8].map { Self.items[$0] }, working: false, model: model, open: $open)
                    Text("run · working").opFont(.overline).foregroundStyle(c.faintForeground)
                    RunLine(items: [Self.items[5]], working: true, model: model, open: $open)
                    ForEach(Self.items, id: \.id) { item in
                        Text(item.type + (item.status == "completed" ? "" : " · \(item.status)"))
                            .opFont(.overline).foregroundStyle(c.faintForeground)
                        CanvasItemView(item: item, model: model, open: $open)
                    }
                }
                .padding(16)
            }
        }
        .background(c.background)
        .navigationTitle("Canvas gallery")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear {
            if model == nil { model = SessionScreenModel(hostId: "gallery", sessionId: "gallery", manager: app.transport.manager) }
        }
    }

    static func item(_ n: Int, _ type: String, _ body: JSONValue, status: String = "completed") -> SessionItem {
        SessionItem(id: "g\(n)", sessionId: "gallery", turnId: "t", ordinal: n, type: type, status: status,
                    startedAt: "2026-12-01T00:00:00Z", body: body)
    }

    static let markdown = """
        ## Why the handshake fails

        The relay **never** sees plaintext; each record is sealed with *ChaCha20-Poly1305* and a `u64` counter. See [the spec](https://example.com).

        - Counters advance only on success
        - [x] Vectors pass
        - [ ] Live relay
          1. IK first
          2. KK after

        > A changed host key is a hard stop.

        ```swift
        let record = try cipher.seal(plaintext)
        ```

        | Pattern | Message 1 | Message 2 |
        |:--|--:|--:|
        | IK | 96 | 48 |
        | KK | 48 | 48 |

        ---

        Done.
        """

    static let items: [SessionItem] = [
        item(1, "user_message", .object(["text": "Why does the handshake fail on Safari?", "intent": "start"])),
        item(2, "reasoning", .object(["text": "Looking at the prologue construction first."])),
        item(3, "assistant_message", .object(["text": .string(markdown)])),
        item(4, "command", .object(["command": "go test ./internal/securechannel/...", "output": "ok  \tgithub.com/andyjmorgan/outpost/internal/securechannel\t0.412s", "exitCode": 0])),
        item(5, "command", .object(["command": "npm run build", "output": "error TS2339: Property 'seal' does not exist", "exitCode": 2]), status: "failed"),
        item(6, "command", .object(["command": "make test"]), status: "running"),
        item(7, "tool", .object(["name": "Read", "input": ["path": "/srv/outpost/README.md"], "output": "# Outpost"])),
        item(8, "file_change", .object(["changes": [["path": "internal/server/server.go", "diff": "@@ -385,4 +385,6 @@\n-\tcase <-c.done:\n+\tcase msg := <-c.out:"]]])),
        item(9, "web_search", .object(["query": "swift cryptokit chacha20 nonce"])),
        item(10, "notice", .object(["text": "The model was switched to Model One for this turn."])),
        item(11, "compaction", .object([:])),
        item(12, "assistant_message", .object(["text": "Starting on the record layer"]), status: "interrupted"),
        item(13, "hologram", .object(["shape": "a type this build has never seen", "count": 3])),
    ]
}
