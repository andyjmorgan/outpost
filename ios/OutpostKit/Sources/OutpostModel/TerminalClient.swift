import Foundation
import Observation
import OutpostTransport

/// What a terminal needs from a machine connection: calls, notifications and the byte streams.
public protocol TerminalLink: AnyObject, Sendable {
    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue
    func notifications(_ method: String) async -> AsyncStream<JSONValue>
    func readStream(_ channel: Int) async -> AsyncThrowingStream<Data, Error>
    func writeStream(_ channel: Int, offset: Int, _ bytes: Data) async -> Int
    func waitForClose() async -> CloseReason
    var closeReason: CloseReason? { get async }
}

extension HostChannel: TerminalLink {}

/// The machine refused a terminal connection: it isn't one that carries streams.
public struct NoTerminalLink: Error, Sendable {
    public init() {}
}

/// One shell on a machine, from the client's side: open, stream both ways, rejoin after a drop.
/// A port of web/src/terminal/TerminalView.tsx's connection rules.
@MainActor @Observable
public final class TerminalClient {
    public enum State: Equatable, Sendable {
        case opening, live, reconnecting, notConnected, takenOver, gone
        case exited(code: Int)
        case closed

        /// The banner's words, or nil when there is nothing to say.
        public var note: String? {
            switch self {
            case .opening: "Opening…"
            case .reconnecting: "Reconnecting…"
            case .notConnected: "Not connected"
            case .takenOver: "Open in another window"
            case .live, .gone, .exited, .closed: nil
            }
        }

        public var offersRetry: Bool { self == .notConnected || self == .takenOver }

        /// Nothing will rejoin by itself from here.
        public var ended: Bool {
            switch self {
            case .gone, .exited, .closed: true
            default: false
            }
        }
    }

    public static let waits: [Duration] = [.seconds(1), .seconds(2), .seconds(5), .seconds(10)]
    public static let attempts = waits.count + 1
    public static let endedLine = Data("\r\n\u{1B}[2m[the shell ended]\u{1B}[0m\r\n".utf8)

    public let id: String
    public let hostId: String
    public let command: [String]?
    public let cwd: String?
    public private(set) var state: State = .opening

    /// Output bytes, in order, for the emulator.
    @ObservationIgnored public var output: (Data) -> Void = { _ in }
    /// The process exited by itself, with its code.
    @ObservationIgnored public var onExit: (Int) -> Void = { _ in }

    @ObservationIgnored private let connect: @Sendable (String) async throws -> TerminalLink
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private var moving = false
    @ObservationIgnored private var link: TerminalLink?
    @ObservationIgnored private var channel: Int?
    @ObservationIgnored private var received = 0
    @ObservationIgnored private var sent = 0
    @ObservationIgnored private var opened = false
    @ObservationIgnored private var started = false
    @ObservationIgnored private var tries = 0
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var size = (cols: 80, rows: 24)
    @ObservationIgnored private var sentSize: (cols: Int, rows: Int)?
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var timer: Task<Void, Never>?
    @ObservationIgnored private var resizeTimer: Task<Void, Never>?
    @ObservationIgnored private var input: AsyncStream<Data>.Continuation?

    public init(id: String = "term-" + UUID().uuidString.lowercased(), hostId: String, command: [String]? = nil, cwd: String? = nil,
                connect: @escaping @Sendable (String) async throws -> TerminalLink,
                sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.id = id
        self.hostId = hostId
        self.command = command
        self.cwd = cwd
        self.connect = connect
        self.sleep = sleep
    }

    // MARK: Driving

    /// Opens the shell with the view's real grid. Later calls only resize.
    public func start(cols: Int, rows: Int) {
        size = (max(1, cols), max(1, rows))
        guard !started else { return resize(cols: cols, rows: rows) }
        started = true
        Task { await attach() }
    }

    public var isStarted: Bool { started }

    /// Debounced 100 ms; only the last size goes out.
    public func resize(cols: Int, rows: Int) {
        size = (max(1, cols), max(1, rows))
        guard state == .live else { return }
        resizeTimer?.cancel()
        let sleep = sleep
        resizeTimer = Task { [weak self] in
            try? await sleep(.milliseconds(100))
            guard !Task.isCancelled else { return }
            self?.sendSize()
        }
    }

    /// Keys, pastes and the emulator's own replies. Dropped while not live.
    public func send(_ bytes: Data) {
        guard state == .live, !bytes.isEmpty else { return }
        input?.yield(bytes)
    }

    public func retry() {
        guard !state.ended else { return }
        tries = 0
        state = .reconnecting
        Task { await attach() }
    }

    /// The app is back in front: rejoin now rather than wait out a back-off.
    public func wake() {
        guard started, !state.ended, state != .live, state != .takenOver else { return }
        retry()
    }

    /// Ends the shell on the machine. A tmux session it was attached to lives on.
    public func close() {
        guard state != .closed else { return }
        let wasOpened = opened, ended = state.ended
        state = .closed
        teardown()
        guard wasOpened, !ended else { return }
        let connect = connect, id = id, hostId = hostId, link = link
        Task {
            let target: TerminalLink? = if let link, await link.closeReason == nil { link } else { try? await connect(hostId) }
            _ = try? await target?.call("process.kill", .object(["id": .string(id), "signal": .string("HUP")]), timeout: .seconds(10))
        }
    }

    // MARK: Attaching

    private func attach() async {
        guard !state.ended else { return }
        timer?.cancel()
        generation += 1
        let mine = generation
        do {
            let link = try await connect(hostId)
            guard mine == generation, !state.ended else { return }
            let exits = await link.notifications("process.exited")
            if opened {
                guard try await reattach(link) else { return }
            } else {
                do {
                    let result = try await link.call(HostMethods.terminalOpen, TerminalOpenParams(
                        id: id, cols: size.cols, rows: size.rows, cwd: cwd, allowOutsideHome: true, command: command))
                    opened = true
                    if state == .closed { return kill(on: link) }
                    channel = result.channel
                } catch let error as RpcError where error.message.range(of: "already in use", options: .caseInsensitive) != nil {
                    opened = true
                    if state == .closed { return kill(on: link) }
                    guard try await reattach(link) else { return }
                }
            }
            guard mine == generation, !state.ended, let channel else { return }
            tries = 0
            listen(link, channel: channel, exits: exits, generation: mine)
            moving = false
            state = .live
            sentSize = nil
            sendSize()
        } catch {
            guard mine == generation, !state.ended else { return }
            if opened, let rpc = error as? RpcError,
               rpc.message.range(of: "not found|no such|unknown", options: [.regularExpression, .caseInsensitive]) != nil {
                output(Self.endedLine)
                state = .gone
                teardown()
                return
            }
            tries += 1
            if tries >= Self.attempts {
                state = .notConnected
                return
            }
            state = .reconnecting
            let wait = Self.waits[tries - 1], sleep = sleep
            timer = Task { [weak self] in
                try? await sleep(wait)
                guard !Task.isCancelled else { return }
                await self?.attach()
            }
        }
    }

    /// Rejoins the shell still running on the machine; false when it has exited.
    private func reattach(_ link: TerminalLink) async throws -> Bool {
        let result = try await link.call(HostMethods.processReattach, ProcessReattachParams(id: id, offsets: ProcessOffsets(tty: received)))
        guard state != .closed else { return false }
        guard result.running else {
            exit(code: result.exitCode ?? 0)
            return false
        }
        channel = result.channels.tty ?? result.channels.stdout
        sent = result.offsets.stdin ?? sent
        return true
    }

    private func listen(_ link: TerminalLink, channel: Int, exits: AsyncStream<JSONValue>, generation mine: Int) {
        stopListening()
        self.link = link
        self.channel = channel
        let (pending, continuation) = AsyncStream<Data>.makeStream()
        input = continuation
        let start = sent
        tasks.append(Task { [weak self] in
            var at = start
            for await bytes in pending {
                at = await link.writeStream(channel, offset: at, bytes)
                self?.sent = at
            }
        })
        tasks.append(Task { [weak self] in
            let stream = await link.readStream(channel)
            do {
                for try await bytes in stream {
                    guard let self, mine == self.generation else { return }
                    self.received += bytes.count
                    self.output(bytes)
                }
            } catch let error as StreamError {
                guard let self, mine == self.generation, !self.state.ended else { return }
                if error.message.range(of: "reattached", options: .caseInsensitive) != nil {
                    self.lost(.takenOver)
                } else {
                    self.lost(.reconnecting)
                    await self.attach()
                }
            } catch {}
        })
        let id = id
        tasks.append(Task { [weak self] in
            for await value in exits {
                guard let exited = try? value.decode(ProcessExitedParams.self), exited.id == id else { continue }
                guard let self, mine == self.generation else { return }
                self.exit(code: exited.exitCode)
                return
            }
        })
        tasks.append(Task { [weak self] in
            let reason = await link.waitForClose()
            guard let self, mine == self.generation, !self.state.ended, self.state != .takenOver else { return }
            guard reason == .known(.relayMoved) else {
                self.lost(.reconnecting)
                return await self.attach()
            }
            self.stopListening()
            self.moving = true
            let sleep = self.sleep
            Task { [weak self] in
                try? await sleep(.seconds(1))
                guard let self, self.moving, self.state == .live else { return }
                self.state = .reconnecting
            }
            await self.attach()
        })
    }

    private func lost(_ next: State) {
        stopListening()
        state = next
    }

    private func exit(code: Int) {
        guard !state.ended else { return }
        state = .exited(code: code)
        teardown()
        onExit(code)
    }

    private func sendSize() {
        guard state == .live, let link else { return }
        if let sentSize, sentSize == size { return }
        sentSize = size
        let params = ProcessResizeParams(id: id, cols: size.cols, rows: size.rows)
        Task { _ = try? await link.call(HostMethods.processResize, params) }
    }

    private func kill(on link: TerminalLink) {
        let id = id
        Task { _ = try? await link.call(HostMethods.processKill, ProcessKillParams(id: id, signal: "HUP")) }
    }

    private func stopListening() {
        input?.finish()
        input = nil
        tasks.forEach { $0.cancel() }
        tasks = []
        link = nil
    }

    private func teardown() {
        generation += 1
        timer?.cancel()
        resizeTimer?.cancel()
        let link = link
        stopListening()
        self.link = link
    }
}

extension TerminalLink {
    func call<P, R>(_ method: HostMethod<P, R>, _ params: P, timeout: Duration = .seconds(30)) async throws -> R {
        let value = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(params))
        return try await call(method.name, value == .null ? nil : value, timeout: timeout).decode(R.self)
    }
}
