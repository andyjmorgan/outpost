// Command outpost-mcp is Outpost's MCP service: claude.ai and other MCP clients sign in through
// the identity provider and reach the account's machines with its one Outpost MCP key, which a
// trusted browser turns on from Preferences.
package main

import (
	"context"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/mcpserver"
)

var version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func must(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("set %s", key)
	}
	return v
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	secret, err := hex.DecodeString(must("OUTPOST_MCP_SECRET"))
	if err != nil {
		log.Fatal("OUTPOST_MCP_SECRET must be hex")
	}
	keys, err := mcpserver.NewKeys(secret)
	if err != nil {
		log.Fatal(err)
	}
	cfg := mcpserver.Config{
		Issuer:        must("OAUTH_ISSUER"),
		Audience:      env("OAUTH_AUDIENCE", "outpost"),
		Scopes:        strings.Split(env("OAUTH_SCOPES", "openid,profile,email,offline_access,mcp:outpost"), ","),
		RequiredScope: env("OAUTH_REQUIRED_SCOPE", "mcp:outpost"),
		PublicURL:     strings.TrimSuffix(must("MCP_PUBLIC_URL"), "/"),
		Outpost:       strings.TrimSuffix(must("OUTPOST_URL"), "/"),
		WebURL:        strings.TrimSuffix(must("OUTPOST_WEB_URL"), "/"),
		Keys:          keys,
		Version:       version,
	}
	ctx := context.Background()
	s, err := mcpserver.New(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	addr := env("ADDR", "0.0.0.0:8080")
	log.Printf("outpost-mcp %s on %s for %s", version, addr, cfg.PublicURL)
	srv := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
