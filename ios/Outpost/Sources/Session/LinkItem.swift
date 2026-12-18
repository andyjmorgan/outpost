import OutpostModel
import OutpostTransport
import SafariServices
import SwiftUI

/// The localhost address a sign-in ends on is unreachable from the phone, so it is pasted back and replayed on the machine.
struct LoginLinkCard: View {
    enum Phase: Equatable {
        case idle, sending, done
        case failed(String)
    }

    let item: SessionItem
    let model: SessionScreenModel
    var preview = false
    var viewOnly = false
    @State private var pasted: String
    @State private var phase: Phase
    @State private var copied = false
    @State private var safari = false
    @State private var dismissed = false
    @Environment(\.op) private var c
    @Environment(\.openURL) private var openURL

    init(item: SessionItem, model: SessionScreenModel, preview: Bool = false, viewOnly: Bool = false,
         pasted: String = "", phase: Phase = .idle) {
        self.item = item
        self.model = model
        self.preview = preview
        self.viewOnly = viewOnly
        _pasted = State(initialValue: pasted)
        _phase = State(initialValue: phase)
    }

    private var link: String { item.text("url") ?? "" }
    private var port: Int? { item.body["redirectPort"]?.intValue }
    private var canSteer: Bool { preview ? !viewOnly : model.canSteer }

    private var openable: URL? {
        guard let url = URL(string: link), WebLink.opens(url) else { return nil }
        return url
    }

    private var title: String {
        if let server = item.text("server"), !server.isEmpty { return "Sign in to \(server)" }
        guard let parts = URLComponents(string: link), let host = parts.host, !host.isEmpty else { return "Sign in" }
        let standard = parts.scheme?.lowercased() == "https" ? 443 : 80
        return "Sign in at \(host.lowercased())" + (parts.port.map { $0 == standard ? "" : ":\($0)" } ?? "")
    }

    private var expired: Bool {
        guard let started = Timestamp.parse(item.startedAt) else { return false }
        return Date.now.timeIntervalSince(started) > 600
    }

    private var key: String { "\(item.sessionId)/\(item.id)" }

    var body: some View {
        Group {
            if dismissed { collapsed } else { card }
        }
        .onAppear { dismissed = DismissedLinks.contains(key) }
    }

    /// Nothing on the wire answers a sign-in link, so dismissing it is this device's own choice.
    private var collapsed: some View {
        Button {
            DismissedLinks.set(key, false)
            withAnimation(.easeInOut(duration: 0.2)) { dismissed = false }
        } label: {
            HStack(spacing: 8) {
                OPIcon.keyRound.view(size: 12)
                Text(verbatim: title).opFont(.footnote).lineLimit(1)
                Spacer(minLength: 0)
                OPIcon.chevronRight.view(size: 12)
            }
            .foregroundStyle(c.faintForeground)
            .frame(minHeight: 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title), dismissed")
        .accessibilityHint("Shows the sign-in link again")
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                OPIcon.keyRound.view(size: 14).foregroundStyle(c.info)
                Text(verbatim: title).opFont(.callout).fontWeight(.semibold).foregroundStyle(c.foreground)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                Button {
                    DismissedLinks.set(key, true)
                    withAnimation(.easeInOut(duration: 0.2)) { dismissed = true }
                } label: {
                    OPIcon.x.view(size: 12).foregroundStyle(c.mutedForeground)
                        .frame(width: 24, height: 24).contentShape(Rectangle().inset(by: -10))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Dismiss")
                .help("Dismiss")
            }
            HStack(spacing: 6) {
                Button("Open", action: open).opStyle(.accentOutline, size: .small).disabled(openable == nil)
                Button(copied ? "Copied" : "Copy link", action: copy).opStyle(.outline, size: .small)
            }
            .padding(.top, 10)
            if let port, phase != .done {
                pasteRow(port).padding(.top, 10)
                if expired {
                    Text("This link has expired.").opFont(.footnote).foregroundStyle(c.faintForeground).padding(.top, 6)
                }
            }
            switch phase {
            case .done:
                HStack(spacing: 6) {
                    OPIcon.check.view(size: 14)
                    Text("Signed in on the machine.")
                }
                .opFont(.footnote).foregroundStyle(c.success).padding(.top, 8)
                .accessibilityElement(children: .combine)
            case .failed(let message):
                Text(verbatim: message).opFont(.footnote).foregroundStyle(c.danger).padding(.top, 6)
            case .idle, .sending:
                EmptyView()
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .accessibilityElement(children: .contain)
        .sensoryFeedback(.success, trigger: copied) { _, now in now }
        .sensoryFeedback(.success, trigger: phase) { _, now in now == .done }
        .sheet(isPresented: $safari) {
            if let openable { SafariView(url: openable).ignoresSafeArea() }
        }
    }

    private func pasteRow(_ port: Int) -> some View {
        HStack(spacing: 6) {
            TextField("", text: $pasted, prompt: Text(verbatim: "localhost:\(port)").foregroundStyle(c.faintForeground))
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.done)
                .opField(mono: true)
                .onSubmit(finish)
                .onChange(of: pasted) { if case .failed = phase { phase = .idle } }
                .disabled(phase == .sending)
                .accessibilityLabel("The address the sign-in ended on")
            Button("Finish", action: finish).opStyle(.outline, size: .small)
                .disabled(!canSteer || pasted.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || phase == .sending)
        }
    }

    private func open() {
        guard let openable else { return }
        if port != nil { openURL(openable) } else { safari = true }
    }

    private func copy() {
        UIPasteboard.general.string = link
        copied = true
        Task {
            try? await Task.sleep(for: .seconds(1.5))
            copied = false
        }
    }

    private func finish() {
        guard let port, canSteer, phase != .sending else { return }
        let text = pasted.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        switch Self.callback(text, port: port) {
        case .failure(let refusal):
            phase = .failed(refusal.message)
        case .success(let pathAndQuery):
            phase = .sending
            Task {
                let next: Phase
                if preview {
                    next = .done
                } else {
                    do {
                        let status = try await model.loopback(port: port, pathAndQuery: pathAndQuery)
                        next = (200..<400).contains(status) ? .done : .failed("The machine answered \(status).")
                    } catch let rpc as RpcError where !rpc.message.isEmpty {
                        next = .failed(rpc.message)
                    } catch {
                        next = .failed("The machine could not be reached.")
                    }
                }
                phase = next
                if next == .done { AccessibilityNotification.Announcement("Signed in on the machine.").post() }
            }
        }
    }

    struct Refusal: Error, Equatable { let message: String }

    static func callback(_ text: String, port: Int) -> Result<String, Refusal> {
        let address = text.trimmingCharacters(in: .whitespacesAndNewlines)
        // Safari can leave the scheme off a copied localhost address.
        let bareLoopback = address.range(of: #"^(?:localhost|127\.0\.0\.1|\[::1\])(?::[0-9]+)?(?:[/?#]|$)"#,
                                         options: [.regularExpression, .caseInsensitive]) != nil
        let normalized = bareLoopback ? "http://" + address : address
        guard let parts = URLComponents(string: normalized), let scheme = parts.scheme?.lowercased(), !scheme.isEmpty else {
            return .failure(Refusal(message: "That is not an address."))
        }
        let host = (parts.host ?? "").lowercased()
        guard scheme == "http", ["localhost", "127.0.0.1", "::1", "[::1]"].contains(host), (parts.port ?? 80) == port else {
            return .failure(Refusal(message: "It should start with http://localhost:\(port)/"))
        }
        let path = parts.percentEncodedPath.isEmpty ? "/" : parts.percentEncodedPath
        let query = parts.percentEncodedQuery.flatMap { $0.isEmpty ? nil : "?" + $0 } ?? ""
        return .success(path + query)
    }
}

enum DismissedLinks {
    private static let key = "outpost.dismissedLinks"

    static func contains(_ id: String) -> Bool { (UserDefaults.standard.stringArray(forKey: key) ?? []).contains(id) }

    static func set(_ id: String, _ on: Bool) {
        var ids = (UserDefaults.standard.stringArray(forKey: key) ?? []).filter { $0 != id }
        if on { ids.append(id) }
        UserDefaults.standard.set(Array(ids.suffix(200)), forKey: key)
    }
}

private struct SafariView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

extension LoginLinkCard {
    struct GalleryState: Identifiable {
        let id: String
        let item: SessionItem
        var pasted = ""
        var phase: Phase = .idle
        var viewOnly = false
    }

    static var galleryStates: [GalleryState] {
        let now = ISO8601DateFormatter().string(from: .now)
        func link(_ n: Int, _ body: JSONValue, startedAt: String = now) -> SessionItem {
            SessionItem(id: "link\(n)", sessionId: "gallery", turnId: "t", ordinal: 300 + n, type: "link", status: .completed,
                        startedAt: startedAt, body: body)
        }
        let callback: JSONValue = ["id": "l1", "source": "BROWSER", "redirectPort": 4321, "redirectHost": "localhost",
                                   "redirectPath": "/callback",
                                   "url": "https://auth.openai.com/oauth/authorize?client_id=app&redirect_uri=http%3A%2F%2Flocalhost%3A4321%2Fcallback"]
        let back = "http://localhost:4321/callback?code=ac_9f1e3b2&state=7d1c"
        return [
            GalleryState(id: "with callback", item: link(1, callback)),
            GalleryState(id: "no callback", item: link(2, ["id": "l2", "source": "xdg-open", "url": "https://github.com/login/device"])),
            GalleryState(id: "tool server", item: link(3, ["id": "l3", "source": "BROWSER", "server": "linear", "redirectPort": 33418,
                                                           "url": "https://mcp.linear.app/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A33418%2Fcallback"])),
            GalleryState(id: "pasted", item: link(4, callback), pasted: back),
            GalleryState(id: "sending", item: link(5, callback), pasted: back, phase: .sending),
            GalleryState(id: "error · not an address", item: link(6, callback), pasted: "code=ac_9f1e3b2",
                         phase: .failed("That is not an address.")),
            GalleryState(id: "error · wrong port", item: link(7, callback), pasted: "http://localhost:8080/callback?code=ac_9f1e3b2",
                         phase: .failed("It should start with http://localhost:4321/")),
            GalleryState(id: "error · machine answered", item: link(8, callback), pasted: back, phase: .failed("The machine answered 500.")),
            GalleryState(id: "error · refused", item: link(9, callback), pasted: "http://localhost:4321/other?code=ac_9f1e3b2",
                         phase: .failed("the login link on port 4321 calls back to /callback, not /other")),
            GalleryState(id: "error · unreachable", item: link(10, callback), pasted: back, phase: .failed("The machine could not be reached.")),
            GalleryState(id: "done", item: link(11, callback), pasted: back, phase: .done),
            GalleryState(id: "expired", item: link(12, callback, startedAt: "2026-12-01T00:00:00Z")),
            GalleryState(id: "view only", item: link(13, callback), pasted: back, viewOnly: true),
        ]
    }
}
