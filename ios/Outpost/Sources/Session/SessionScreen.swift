import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionScreen: View {
    let app: AppModel
    let hostId: String
    let sessionId: String
    @State private var model: SessionScreenModel?

    var body: some View {
        Group {
            if let model {
                SessionContent(app: app, model: model)
            } else {
                ProgressView()
            }
        }
        .onAppear {
            if model == nil {
                let m = SessionScreenModel(hostId: hostId, sessionId: sessionId, manager: app.transport.manager)
                model = m
                m.start()
            }
        }
        .onDisappear { model?.stop() }
    }
}

private struct SessionContent: View {
    let app: AppModel
    @Bindable var model: SessionScreenModel
    @State private var open: Set<String> = []
    @State private var pinnedToBottom = true
    @State private var showsJump = false
    @State private var showsAgents = false

    /// Background commands of their own; an agent's task belongs on its card.
    private func independentTasks(_ subagents: [SessionItem]) -> [SessionBackgroundTask] {
        let linked = Set(subagents.map(\.id))
        return (model.session?.backgroundTasks ?? []).filter { task in task.itemId.map { !linked.contains($0) } ?? true }
    }
    @FocusState private var composerFocused: Bool
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    private var row: ActivityRow? {
        app.activity.rows.first { $0.hostId == model.hostId && $0.session.id == model.sessionId }
    }

    private var title: String {
        model.session?.displayTitle ?? row?.title ?? "Session"
    }

    var body: some View {
        VStack(spacing: 0) {
            if regular { header }
            conversation
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            VStack(spacing: 0) {
                if let pinned = model.pinnedRequest {
                    ScrollView { RequestCard(request: pinned, model: model, pinned: true,
                                             pendingCount: model.view.state.pendingRequests.count) }
                        .scrollBounceBehavior(.basedOnSize)
                        .frame(maxHeight: 320)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, regular ? 32 : 16)
                        .padding(.bottom, 8)
                        .transition(.opacity.combined(with: .offset(y: 6)))
                }
                composer
            }
            .animation(OPMotion.pinnedIn, value: model.pinnedRequest?.id)
            .background(c.background)
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !regular {
                ToolbarItem(placement: .principal) { compactTitle }
            }
        }
        .onChange(of: model.error) { _, error in
            guard let error else { return }
            app.toasts.show(OPToast(id: "session-error", kind: .error, title: error))
            UINotificationFeedbackGenerator().notificationOccurred(.error)
            model.error = nil
        }
        .onChange(of: model.pinnedRequest?.id) { _, id in
            guard id != nil, let request = model.pinnedRequest else { return }
            UIAccessibility.post(notification: .announcement, argument: "Needs you: \(request.title)")
            UINotificationFeedbackGenerator().notificationOccurred(.warning)
        }
    }

    // MARK: Header

    private var header: some View {
        VStack(alignment: .leading, spacing: 2) {
            if regular {
                Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
            }
            HStack(spacing: 6) {
                Text([row?.machine, row?.folder].compactMap { $0 }.joined(separator: " · "))
                    .opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.middle)
                if let branch = model.session?.git?.branch {
                    HStack(spacing: 4) {
                        OPIcon.gitBranch.view(size: 12)
                        Text(branch).opFont(.monoSmall).lineLimit(1)
                    }
                    .foregroundStyle(c.info)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .background(c.info.opacity(0.15), in: RoundedRectangle(cornerRadius: OPRadius.sm))
                }
                Spacer(minLength: 0)
                connectionPill
            }
        }
        .padding(.horizontal, regular ? 32 : 16)
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private var place: String {
        [row?.machine, row?.folder, model.session?.git?.branch].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// Phone: the machine, folder and branch ride under the title instead of taking a row of their own.
    private var compactTitle: some View {
        VStack(spacing: 0) {
            Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
            HStack(spacing: 6) {
                if case .ready = model.connection {} else { connectionDot }
                Text(place).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.middle)
            }
        }
        .frame(maxWidth: 240)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var connectionDot: some View {
        switch model.connection {
        case .connecting: Circle().fill(c.info).frame(width: 6, height: 6).pulsing(true).accessibilityLabel("Connecting")
        case .ready: EmptyView()
        case .failed(let reason): Circle().fill(reason.isFinal ? c.danger : c.faintForeground).frame(width: 6, height: 6)
            .accessibilityLabel(reason.isFinal ? "Refused" : "Offline")
        }
    }

    @ViewBuilder private var connectionPill: some View {
        switch model.connection {
        case .connecting: OPStatusPill(tone: .info, label: "Connecting", live: true)
        case .ready: EmptyView()
        case .failed(let reason): OPStatusPill(tone: reason.isFinal ? .danger : .muted, label: reason.isFinal ? "Refused" : "Offline", medium: true)
        }
    }

    // MARK: Conversation

    private var conversation: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    if model.view.state.hasMore {
                        Button(model.view.state.loadingOlder ? "Loading…" : "Load older") { Task { await model.older() } }
                            .opStyle(.ghost, size: .small)
                            .frame(maxWidth: .infinity)
                            .onAppear { Task { await model.older() } }
                    }
                    switch model.view.state.phase {
                    case .loading:
                        ProgressView().frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
                    case .missing:
                        OPListEmpty(icon: .messageSquare, title: "This session is not on this machine any more.") { EmptyView() }
                    case .error:
                        OPCallout(tone: .danger) { Text(model.view.state.error ?? CloseReason.other("").message) }
                    case .live:
                        if model.view.state.items.isEmpty {
                            Text("Nothing here yet.").opFont(.footnote).foregroundStyle(c.faintForeground)
                                .frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
                        }
                    }
                    let conversation = Conversation(items: model.view.state.items, requests: model.view.state.requests)
                    ForEach(Array(conversation.blocks.enumerated()), id: \.element.id) { index, block in
                        VStack(alignment: .leading, spacing: 12) {
                            switch block {
                            case .item(let item):
                                CanvasItemView(item: item, model: model, open: $open)
                            case .work(let items):
                                let turn = model.view.state.turns[block.turnId]
                                let working = ["running", "starting"].contains(turn?.status ?? "") && conversation.closesTurn(at: index)
                                RunLine(items: items, working: working,
                                        turnRunning: ["running", "starting"].contains(turn?.status ?? ""), model: model, open: $open)
                            }
                            if conversation.closesTurn(at: index), let turn = model.view.state.turns[block.turnId] {
                                TurnNote(turn: turn)
                            }
                        }
                        .id(block.id)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(.horizontal, regular ? 32 : 16)
                .padding(.top, 16)
                .padding(.bottom, 24)
            }
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            // While pinned, size changes (new items, the pinned card coming or going) keep the end in view;
            // while scrolled up, nothing moves under the reader.
            .defaultScrollAnchor(pinnedToBottom ? .bottom : .top, for: .sizeChanges)
            .scrollDismissesKeyboard(.interactively)
            // Pinned while within 80 pt of the end; the Jump button shows past 240.
            .onScrollGeometryChange(for: CGFloat.self) { g in
                g.contentSize.height + g.contentInsets.bottom - g.visibleRect.maxY
            } action: { _, distance in
                pinnedToBottom = distance < 80
                showsJump = distance > 240
            }

            .overlay(alignment: .bottom) {
                let subagents = model.view.state.items.filter { $0.type == "subagent" && $0.parentItemId == nil }
                let tasks = independentTasks(subagents)
                if !subagents.isEmpty || !tasks.isEmpty {
                    AgentsPill(subagents: subagents, tasks: tasks) { showsAgents = true }
                        .padding(.bottom, 8)
                        .sheet(isPresented: $showsAgents) {
                            AgentsSheet(subagents: subagents, tasks: model.session?.backgroundTasks ?? [],
                                        childrenOf: { agent in model.view.state.items.filter { $0.parentItemId == agent.id } },
                                        model: model)
                        }
                }
            }
            .overlay(alignment: .bottomTrailing) {
                if showsJump {
                    Button { withAnimation { proxy.scrollTo("end", anchor: .bottom) } } label: {
                        OPIcon.symbol("arrow.down").view(size: 14)
                    }
                    .opStyle(.secondary, size: .icon)
                    .clipShape(Circle())
                    .opShadow(.lg)
                    .accessibilityLabel("Jump to latest")
                    .padding(16)
                }
            }
        }
    }

    // MARK: Composer

    private var composer: some View {
        VStack(spacing: 0) {
            HStack(alignment: .bottom, spacing: 6) {
                TextField("", text: $model.draft, prompt: Text(model.placeholder).foregroundStyle(c.faintForeground), axis: .vertical)
                    .lineLimit(1...8)
                    .opFont(.prose)
                    .foregroundStyle(c.foreground)
                    .tint(c.accent)
                    .focused($composerFocused)
                    .disabled(!model.canSteer || model.session == nil)
                    .submitLabel(.send)
                    .onSubmit { pinnedToBottom = true; Task { await model.send() } }
                    .onKeyPress(.return, phases: .down) { press in
                        // Hardware Return sends; Shift-Return is a newline.
                        if press.modifiers.contains(.shift) {
                            model.draft += "\n"
                        } else {
                            pinnedToBottom = true; Task { await model.send() }
                        }
                        return .handled
                    }
                    .padding(.vertical, 4).padding(.horizontal, 6)
                    .frame(minHeight: 36)
                    .accessibilityLabel("Message")
                if model.showsStop {
                    Button {
                        UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
                        Task { await model.interrupt() }
                    } label: {
                        OPIcon.square.view(size: 14).foregroundStyle(c.danger)
                            .frame(width: 28, height: 28)
                            .background(c.danger.opacity(0.15), in: RoundedRectangle(cornerRadius: OPRadius.md))
                            .frame(width: 36, height: 36)
                            .opHitTarget()
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Stop")
                    .keyboardShortcut(".", modifiers: .command)
                }
                Button {
                    UIImpactFeedbackGenerator(style: .light).impactOccurred()
                    pinnedToBottom = true; Task { await model.send() }
                } label: {
                    Group {
                        if model.sending { ProgressView().controlSize(.mini).tint(c.onAccent) } else {
                            OPIcon.arrowUp.view(size: 14).foregroundStyle(c.onAccent)
                        }
                    }
                    .frame(width: 28, height: 28)
                    .background(c.accent, in: RoundedRectangle(cornerRadius: OPRadius.md))
                    .opacity(model.canSend ? 1 : 0.5)
                    .frame(width: 36, height: 36)
                    .opHitTarget()
                }
                .buttonStyle(.plain)
                .disabled(!model.canSend)
                .accessibilityLabel("Send")
            }
            .padding(4)
            .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.lg))
            .opBorder(composerFocused ? c.accent : c.border, radius: OPRadius.lg)
            .overlay(RoundedRectangle(cornerRadius: OPRadius.lg + 3).inset(by: -3)
                .stroke(c.accent.opacity(0.15), lineWidth: 3).opacity(composerFocused ? 1 : 0))
            .padding(.horizontal, regular ? 32 : 16)
            .padding(.top, 8)
            .padding(.bottom, 6)
        }
    }
}
