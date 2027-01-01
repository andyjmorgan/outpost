package desktoprelease

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// Appcast signs the macOS disk image and describes it in Sparkle's RSS format. Sparkle signs
// the archive bytes directly with Ed25519, unlike Outpost's version-bound SHA256SUMS signature.
// A signed disk image also lets Sparkle rotate the Ed25519 key using the app's Developer ID.
func Appcast(dir string, c *Catalog, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("Sparkle needs an Ed25519 signing key")
	}
	if _, ok := update.Parse(c.Version); !ok || !strings.HasPrefix(c.Version, "v") {
		return nil, fmt.Errorf("invalid appcast version %q", c.Version)
	}
	f, ok := c.Find("macos", "universal", "dmg")
	if !ok || f.Name != "Outpost-"+c.Version+"-macos-universal.dmg" || !strings.HasPrefix(f.URL, "https://") {
		return nil, fmt.Errorf("appcast needs the release's macOS disk image over https")
	}
	when, err := time.Parse(time.RFC3339, c.Released)
	if err != nil {
		return nil, fmt.Errorf("appcast release time: %w", err)
	}
	archive, err := os.ReadFile(filepath.Join(dir, f.Name))
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(archive)
	if int64(len(archive)) != f.Size || hex.EncodeToString(digest[:]) != f.SHA256 {
		return nil, fmt.Errorf("%s changed after the catalog was built", f.Name)
	}
	feed := sparkleFeed{Version: "2.0", Namespace: "http://www.andymatuschak.org/xml-namespaces/sparkle"}
	feed.Channel.Title = "Outpost desktop updates"
	feed.Channel.Link = "https://agentoutpost.app"
	feed.Channel.Item = sparkleItem{
		Title: "Outpost " + c.Version, Link: c.Notes,
		Description: changesNotes(c.Changes), FullNotes: c.Notes,
		Version: strings.TrimPrefix(c.Version, "v"), MinimumSystem: "12.0",
		Date: when.UTC().Format(time.RFC1123Z),
		Enclosure: sparkleEnclosure{
			URL: f.URL, Length: f.Size, Type: "application/octet-stream",
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, archive)),
		},
	}
	data, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(append([]byte(xml.Header), data...), '\n'), nil
}

// changesNotes is what is new as the release notes Sparkle shows in its update window, nil
// when the release names no changes. They are plain text (Sparkle 2.4 onward), never markup:
// the feed is no more signed than the catalog.
func changesNotes(changes []string) *sparkleNotes {
	var lines []string
	for _, line := range changes {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, "\u2022 "+line)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return &sparkleNotes{Format: "plain-text", Text: strings.Join(lines, "\n")}
}

type sparkleFeed struct {
	XMLName   xml.Name `xml:"rss"`
	Version   string   `xml:"version,attr"`
	Namespace string   `xml:"xmlns:sparkle,attr"`
	Channel   struct {
		Title string      `xml:"title"`
		Link  string      `xml:"link"`
		Item  sparkleItem `xml:"item"`
	} `xml:"channel"`
}

type sparkleItem struct {
	Title         string           `xml:"title"`
	Link          string           `xml:"link,omitempty"`
	Description   *sparkleNotes    `xml:"description"`
	FullNotes     string           `xml:"sparkle:fullReleaseNotesLink,omitempty"`
	Version       string           `xml:"sparkle:version"`
	MinimumSystem string           `xml:"sparkle:minimumSystemVersion"`
	Date          string           `xml:"pubDate"`
	Enclosure     sparkleEnclosure `xml:"enclosure"`
}

type sparkleNotes struct {
	Format string `xml:"sparkle:format,attr"`
	Text   string `xml:",chardata"`
}

type sparkleEnclosure struct {
	URL       string `xml:"url,attr"`
	Length    int64  `xml:"length,attr"`
	Type      string `xml:"type,attr"`
	Signature string `xml:"sparkle:edSignature,attr"`
}
