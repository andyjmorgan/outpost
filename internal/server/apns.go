package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// APNS sends alerts over a shared HTTP/2 connection pool.
type APNS struct {
	topic, team string
	signer      jose.Signer
	client      *http.Client

	mu     sync.Mutex
	token  string
	issued time.Time
}

// APNSFromEnv builds Apple push from the relay's settings (getenv is os.Getenv): on when any of
// OUTPOST_APNS_TEAM_ID, OUTPOST_APNS_KEY_ID or OUTPOST_APNS_KEY_FILE is set, and an error when
// they are not all set or the key cannot be read. With none of them it is off, and nil. There is
// no switch: OUTPOST_FEATURE_APNS changes nothing.
func APNSFromEnv(getenv func(string) string) (*APNS, error) {
	team, keyID, keyFile := getenv("OUTPOST_APNS_TEAM_ID"), getenv("OUTPOST_APNS_KEY_ID"), getenv("OUTPOST_APNS_KEY_FILE")
	if team == "" && keyID == "" && keyFile == "" {
		return nil, nil
	}
	topic := getenv("OUTPOST_APNS_TOPIC")
	if topic == "" {
		topic = "com.andyjmorgan.outpost"
	}
	return NewAPNS(team, keyID, topic, keyFile)
}

// NewAPNS loads Apple's PKCS#8 .p8 signing key at relay startup.
func NewAPNS(team, keyID, topic, keyFile string) (*APNS, error) {
	if team == "" || keyID == "" || topic == "" || keyFile == "" {
		return nil, errors.New("APNs requires a team ID, key ID, bundle ID and key file")
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("reading APNs key file: %w", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("APNs key file must contain a PKCS#8 private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid APNs private key")
	}
	ec, ok := key.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("APNs requires a P-256 private key")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: ec}, (&jose.SignerOptions{}).WithHeader("kid", keyID))
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP2(true)
	return &APNS{topic: topic, team: team, signer: signer, client: &http.Client{Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (a *APNS) bearer() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.token != "" && now.Sub(a.issued) < 50*time.Minute {
		return a.token, nil
	}
	token, err := jwt.Signed(a.signer).Claims(jwt.Claims{Issuer: a.team, IssuedAt: jwt.NewNumericDate(now)}).Serialize()
	if err == nil {
		a.token, a.issued = token, now
	}
	return token, err
}

var alertText = map[wire.Attention]string{
	wire.AttentionApproval:  "A session needs your approval",
	wire.AttentionQuestion:  "A session has a question for you",
	wire.AttentionFailed:    "A session failed",
	wire.AttentionCompleted: "A session finished",
}

// Only an explicit operator alert carries caller-supplied lock-screen text. One with a reason
// carries none: the phone words it from the loc-key notice.<reason>, in its own language.
type pushAlert struct {
	text      string
	reason    wire.NoticeReason
	attention wire.Attention
	hostID    string
	sessionID *string
	requestID *string
	// Who sent an operator alert. Every ping asks the agent to send it.
	agentName string
	agentIcon string
}

// send reports whether Apple permanently rejected this registration. Never return
// a transport error containing the request URL, which includes the device token.
func (a *APNS) send(ctx context.Context, r pushRegistration, alert pushAlert) (invalid bool, err error) {
	host := "api.push.apple.com"
	if r.Environment == "sandbox" {
		host = "api.sandbox.push.apple.com"
	}
	body, err := apnsPayload(alert)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/3/device/"+r.Token, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("invalid APNs request")
	}
	token, err := a.bearer()
	if err != nil {
		return false, err
	}
	req.Header.Set("authorization", "bearer "+token)
	req.Header.Set("apns-topic", a.topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("apns-expiration", "0") // attention can already have been resolved
	req.Header.Set("content-type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return false, errors.New("APNs transport failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return false, nil
	}
	var failure struct {
		Reason    string
		Timestamp int64 // APNs uses milliseconds since the Unix epoch
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
	switch {
	case resp.StatusCode == 410 && failure.Reason == "Unregistered":
		return failure.Timestamp > 0 && !r.RegisteredAt.After(time.UnixMilli(failure.Timestamp)), nil
	case resp.StatusCode == 400 && (failure.Reason == "BadDeviceToken" || failure.Reason == "DeviceTokenNotForTopic"):
		return true, nil
	default:
		return false, fmt.Errorf("APNs returned HTTP %d", resp.StatusCode)
	}
}

// pushAgent is the sender a phone's notification service extension draws: the name, and the
// icon to fetch when there is one. Without an icon it draws a generic picture.
type pushAgent struct {
	Name    string `json:"name"`
	IconURL string `json:"iconUrl,omitempty"`
}

// apnsPayload is the JSON Apple delivers. With a sender (agentName, only ever on an alert
// about a session) the alert gets a title, mutable-content so the app's extension can add the
// picture, and a thread per session, which for a named agent is the agent. Without one it is
// exactly what it always was.
func apnsPayload(alert pushAlert) ([]byte, error) {
	var text any = alert.text
	if alert.reason != "" {
		text = map[string]string{"loc-key": "notice." + string(alert.reason)}
	}
	aps := map[string]any{"alert": text, "sound": "default"}
	var agent *pushAgent
	if alert.agentName != "" && alert.sessionID != nil {
		withTitle := map[string]string{"title": alert.agentName}
		if alert.reason != "" {
			withTitle["loc-key"] = "notice." + string(alert.reason)
		} else {
			withTitle["body"] = alert.text
		}
		aps["alert"], aps["mutable-content"], aps["thread-id"] = withTitle, 1, *alert.sessionID
		agent = &pushAgent{Name: alert.agentName, IconURL: alert.agentIcon}
	}
	return json.Marshal(struct {
		APS       map[string]any    `json:"aps"`
		HostID    string            `json:"hostId,omitempty"`
		SessionID *string           `json:"sessionId,omitempty"`
		RequestID *string           `json:"requestId,omitempty"`
		Attention wire.Attention    `json:"attention,omitempty"`
		Reason    wire.NoticeReason `json:"reason,omitempty"`
		Agent     *pushAgent        `json:"agent,omitempty"`
	}{APS: aps, HostID: alert.hostID, SessionID: alert.sessionID, RequestID: alert.requestID,
		Attention: alert.attention, Reason: alert.reason, Agent: agent})
}
