package webapp

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"regexp"
	"testing"
)

func TestThemeScriptHash(t *testing.T) {
	html, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindSubmatch(html)
	if m == nil {
		t.Fatal("no inline script in web/index.html")
	}
	sum := sha256.Sum256(m[1])
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != themeScriptHash {
		t.Fatalf("the inline theme script changed: set themeScriptHash to %q", got)
	}
}
