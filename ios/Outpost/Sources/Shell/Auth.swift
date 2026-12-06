import AuthenticationServices
import CryptoKit
import Foundation
import Observation
import OutpostTransport

/// Sign-in with the server's identity provider: the code flow with PKCE, as the web does it, in the system's
/// browser sheet. Tokens live in the Keychain and refresh themselves; a dev server needs none.
@MainActor @Observable
final class Auth {
    enum State: Equatable {
        case checking
        case signedOut
        case signedIn
        case dev
        case failed(String)
    }

    static let scheme = "com.andyjmorgan.outpost"
    static let redirect = "\(scheme):/auth/callback"

    private(set) var state: State = .checking
    private(set) var signingIn = false
    private(set) var signInError: String?
    /// The server's password_signin switch: a link to the identity provider's own page.
    private(set) var passwordSignIn = false
    let server: URL

    @ObservationIgnored private let identity: Identity
    @ObservationIgnored private let store: SecureStore
    @ObservationIgnored private var config: ServerConfig?
    @ObservationIgnored private var tokens: Tokens?
    @ObservationIgnored private var refreshing: Task<Tokens, Error>?
    @ObservationIgnored private let presenter = Presenter()

    struct Tokens: Codable {
        var access: String
        var refresh: String?
        var id: String
        var expiresAt: Date
    }

    init(server: URL, identity: Identity, store: SecureStore) {
        self.server = server
        self.identity = identity
        self.store = store
    }

    var name: String? { tokens.flatMap { Self.claims($0.id) }.flatMap { $0["name"] as? String ?? $0["preferred_username"] as? String } }
    var email: String? { tokens.flatMap { Self.claims($0.id) }?["email"] as? String }
    var subject: String? { tokens.flatMap { Self.claims($0.id) }?["sub"] as? String }

    func start() async {
        state = .checking
        do {
            let config = try await RelayAPI.config(server: server)
            self.config = config
            if config.dev { state = .dev; return }
            passwordSignIn = (try? await RelayAPI.features(server: server))?["password_signin"] == true
            tokens = (try? store.read(StoreAccount.tokens)).flatMap { try? JSONDecoder().decode(Tokens.self, from: $0) }
            guard tokens != nil else { state = .signedOut; return }
            _ = try? await fresh()
            state = tokens == nil ? .signedOut : .signedIn
        } catch {
            state = .failed("Outpost could not reach \(server.host() ?? server.absoluteString). Check your connection and try again.")
        }
    }

    // MARK: Tokens for the transport

    func accessToken() async throws -> String {
        if state == .dev { return "dev" }
        return try await fresh().access
    }

    /// A machine this device hasn't met accepts only an unexpired token carrying this device's key as its nonce.
    func idToken() async throws -> String {
        if state == .dev { return identity.keyNonce }
        let id = try await fresh().id
        guard pairs(id) else { throw ChannelClosed(.known(.signInToPair)) }
        return id
    }

    private func pairs(_ id: String) -> Bool {
        guard let claims = Self.claims(id), claims["nonce"] as? String == identity.keyNonce,
              let exp = claims["exp"] as? TimeInterval else { return false }
        return Date(timeIntervalSince1970: exp).timeIntervalSinceNow > 30
    }


    /// Single flight: concurrent callers share one refresh, so a rotated refresh token is never spent twice.
    private func fresh() async throws -> Tokens {
        guard let tokens else { throw SignedOut() }
        if tokens.expiresAt.timeIntervalSinceNow > 60 { return tokens }
        if let refreshing { return try await refreshing.value }
        let task = Task { try await refresh(tokens) }
        refreshing = task
        defer { refreshing = nil }
        return try await task.value
    }

    private func refresh(_ old: Tokens) async throws -> Tokens {
        guard let refresh = old.refresh, let clientId = config?.clientId else { throw SignedOut() }
        var lastError: Error = SignedOut()
        for wait in [0, 1, 3, 8] {
            if wait > 0 { try await Task.sleep(for: .seconds(wait)) }
            do {
                let response = try await token(["grant_type": "refresh_token", "refresh_token": refresh, "client_id": clientId])
                // Keycloak drops the nonce from a refreshed identity token, so the interactive one is kept.
                let id = response.id_token.flatMap { pairs($0) ? $0 : nil } ?? old.id
                let next = Tokens(access: response.access_token, refresh: response.refresh_token ?? refresh,
                                  id: id, expiresAt: Date().addingTimeInterval(response.expires_in))
                save(next)
                return next
            } catch let refused as Refused {
                // Only the provider saying no signs out; a network failure keeps the sign-in and retries.
                save(nil)
                state = .signedOut
                // Not awaited here: the teardown ends connections that may be waiting on this refresh.
                Task { await self.willSignOut?() }
                throw refused
            } catch {
                lastError = error
            }
        }
        throw lastError
    }

    // MARK: Sign-in

    enum Provider: String, CaseIterable, Identifiable {
        case google, github, microsoft, apple
        var id: String { rawValue }

        /// In alphabetical order, the same as the web and Keycloak's own sign-in page.
        static let offered: [Provider] = [.apple, .github, .google, .microsoft]
    }

    func signIn(with provider: Provider? = nil) async {
        guard let config, let authorize = config.authorizationEndpoint, let clientId = config.clientId,
              var url = URLComponents(string: authorize) else { return }
        signingIn = true
        signInError = nil
        defer { signingIn = false }
        let verifier = Self.random(32)
        let state = Self.random(16)
        let challenge = Data(SHA256.hash(data: Data(verifier.utf8))).base64URLNoPadding
        url.queryItems = [
            .init(name: "client_id", value: clientId),
            .init(name: "redirect_uri", value: Self.redirect),
            .init(name: "response_type", value: "code"),
            .init(name: "scope", value: "openid profile email offline_access"),
            .init(name: "nonce", value: identity.keyNonce),
            .init(name: "state", value: state),
            .init(name: "code_challenge", value: challenge),
            .init(name: "code_challenge_method", value: "S256"),
            .init(name: "response_mode", value: "query"),
        ] + (provider.map { [.init(name: "kc_idp_hint", value: $0.rawValue)] } ?? [])
        guard let authorizeURL = url.url else { return }
        do {
            let callback = try await presenter.authenticate(authorizeURL, scheme: Self.scheme)
            let items = URLComponents(url: callback, resolvingAgainstBaseURL: false)?.queryItems ?? []
            func item(_ name: String) -> String? { items.first { $0.name == name }?.value }
            guard item("state") == state, let code = item("code") else {
                signInError = item("error_description") ?? (item("error") != nil ? "Sign-in was refused." : nil)
                return
            }
            let response = try await token(["grant_type": "authorization_code", "redirect_uri": Self.redirect, "code": code,
                                             "code_verifier": verifier, "client_id": clientId])
            guard let id = response.id_token, Self.claims(id)?["nonce"] as? String == identity.keyNonce else {
                signInError = "The sign-in didn't match this device. Try again."
                return
            }
            save(Tokens(access: response.access_token, refresh: response.refresh_token, id: id,
                        expiresAt: Date().addingTimeInterval(response.expires_in)))
            self.state = .signedIn
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return
        } catch {
            signInError = "Sign-in did not complete. Try again."
        }
    }

    @ObservationIgnored var willSignOut: (@MainActor () async -> Void)?

    /// remote: false skips the provider's logout page, for an account the server has already removed.
    func signOut(remote: Bool = true) async {
        await willSignOut?()
        let idToken = tokens?.id
        save(nil)
        state = .signedOut
        guard remote, let endpoint = config?.endSessionEndpoint, var url = URLComponents(string: endpoint) else { return }
        url.queryItems = [
            .init(name: "client_id", value: config?.clientId),
            .init(name: "post_logout_redirect_uri", value: "\(Self.scheme):/"),
        ] + (idToken.map { [.init(name: "id_token_hint", value: $0)] } ?? [])
        guard let logoutURL = url.url else { return }
        _ = try? await presenter.authenticate(logoutURL, scheme: Self.scheme)
    }

    // MARK: Plumbing

    private struct TokenResponse: Decodable {
        let access_token: String
        let refresh_token: String?
        let id_token: String?
        let expires_in: TimeInterval
    }

    private struct Refused: Error {}
    struct SignedOut: Error {}

    private func token(_ form: [String: String]) async throws -> TokenResponse {
        var request = URLRequest(url: server.appending(path: "api/v1/auth/token"), timeoutInterval: 20)
        request.httpMethod = "POST"
        request.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        var body = URLComponents()
        body.queryItems = form.map { URLQueryItem(name: $0.key, value: $0.value) }
        request.httpBody = Data((body.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B").utf8)
        let (data, response) = try await URLSession.shared.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        if status == 400 || status == 401 { throw Refused() }
        guard (200..<300).contains(status) else { throw URLError(.badServerResponse) }
        return try JSONDecoder().decode(TokenResponse.self, from: data)
    }

    private func save(_ tokens: Tokens?) {
        self.tokens = tokens
        if let tokens, let data = try? JSONEncoder().encode(tokens) {
            try? store.write(StoreAccount.tokens, data)
        } else {
            try? store.delete(StoreAccount.tokens)
        }
    }

    private static func random(_ bytes: Int) -> String {
        Data((0..<bytes).map { _ in UInt8.random(in: .min ... .max) }).base64URLNoPadding
    }

    /// The ID token's claims, unverified: the relay and the machines check the signature.
    static func claims(_ jwt: String) -> [String: Any]? {
        let parts = jwt.split(separator: ".")
        guard parts.count >= 2 else { return nil }
        var payload = String(parts[1]).replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        payload += String(repeating: "=", count: (4 - payload.count % 4) % 4)
        guard let data = Data(base64Encoded: payload) else { return nil }
        return try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    }
}

/// Hosts the system sign-in sheet and hands back the callback URL.
private final class Presenter: NSObject, ASWebAuthenticationPresentationContextProviding {
    private var session: ASWebAuthenticationSession?

    @MainActor
    func authenticate(_ url: URL, scheme: String) async throws -> URL {
        try await withCheckedThrowingContinuation { continuation in
            let session = ASWebAuthenticationSession(url: url, callback: .customScheme(scheme)) { callback, error in
                if let callback { continuation.resume(returning: callback) } else {
                    continuation.resume(throwing: error ?? URLError(.cancelled))
                }
            }
            // Keep the provider's session cookie, so signing in again later needs no typing.
            session.prefersEphemeralWebBrowserSession = false
            session.presentationContextProvider = self
            self.session = session
            session.start()
        }
    }

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.keyWindow }.first ?? ASPresentationAnchor()
        }
    }
}
