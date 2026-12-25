// Package update verifies, downloads and installs signed pm releases.
package update

import (
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	ManifestName  = "manifest.json"
	SignatureName = ManifestName + ".sig"
	MaxManifest   = 128 << 10
	MaxFile       = 150 << 20
)

//go:embed release.json
var releaseJSON []byte

type Config struct {
	Repo      string `json:"repo"`
	PublicKey string `json:"public_key"`
}

func Embedded() (c Config) {
	_ = json.Unmarshal(releaseJSON, &c)
	return
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
var fileName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var reservedFile = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

func plainName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	return fileName.MatchString(name) && !strings.HasSuffix(name, ".") &&
		!reservedFile.MatchString(stem) && !strings.EqualFold(name, ManifestName) && !strings.EqualFold(name, SignatureName)
}

func (c Config) Key() (ed25519.PublicKey, error) {
	if !repoName.MatchString(c.Repo) {
		return nil, errors.New("invalid release repository")
	}
	b, err := base64.StdEncoding.DecodeString(c.PublicKey)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("invalid release public key")
	}
	return ed25519.PublicKey(b), nil
}

type File struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Version   string `json:"version"`
	Published string `json:"published"`
	Notes     string `json:"notes"`
	Files     []File `json:"files"`
}

func Verify(data, sig []byte, key ed25519.PublicKey) (Manifest, error) {
	var m Manifest
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if len(data) > MaxManifest || len(sig) > 256 || len(key) != ed25519.PublicKeySize || err != nil || !ed25519.Verify(key, data, signature) {
		return m, errors.New("release manifest signature is invalid")
	}
	if err := json.Unmarshal(data, &m); err != nil || !ValidVersion(m.Version) || len(m.Files) == 0 {
		return Manifest{}, errors.New("release manifest is invalid")
	}
	if _, err := time.Parse(time.RFC3339, m.Published); err != nil {
		return Manifest{}, errors.New("release publication date is invalid")
	}
	platforms, names := map[string]bool{}, map[string]bool{}
	for _, f := range m.Files {
		raw, err := hex.DecodeString(f.SHA256)
		platform, name := f.OS+"/"+f.Arch, strings.ToLower(f.Name)
		if f.OS == "" || f.Arch == "" || !plainName(f.Name) || f.Size <= 0 || f.Size > MaxFile ||
			err != nil || len(raw) != 32 || platforms[platform] || names[name] {
			return Manifest{}, errors.New("release manifest has an invalid file entry")
		}
		platforms[platform], names[name] = true, true
	}
	return m, nil
}

type Client struct {
	config Config
	base   string
	http   *http.Client
}

func NewClient() *Client {
	c := Embedded()
	return newClient(c, "https://github.com/"+c.Repo+"/releases", nil)
}

func newClient(config Config, base string, transport *http.Transport) *Client {
	if transport == nil {
		transport = &http.Transport{TLSHandshakeTimeout: 10 * time.Second, DisableCompression: true}
	}
	return &Client{config: config, base: base, http: &http.Client{
		Transport: transport, Timeout: 15 * time.Minute, // allows slow connections
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			h := req.URL.Hostname()
			if len(via) >= 6 || req.URL.Scheme != "https" || req.URL.User != nil ||
				(req.URL.Port() != "" && req.URL.Port() != "443") ||
				(h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com")) {
				return errors.New("release download redirected to an untrusted address")
			}
			req.Header.Del("Referer")
			return nil
		},
	}}
}

func (c *Client) Enabled() bool       { return c != nil && c.config.PublicKey != "" }
func (c *Client) ReleasePage() string { return "https://github.com/" + c.config.Repo + "/releases" }

func (c *Client) read(ctx context.Context, path string, dst io.Writer, maxBytes int64) (int64, error) {
	u, err := url.Parse(c.base + path)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return 0, errors.New("release downloads require HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "pm")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("release download returned HTTP %d", res.StatusCode)
	}
	if res.ContentLength > maxBytes {
		return 0, errors.New("release download exceeds its size limit")
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, maxBytes+1))
	if n > maxBytes {
		return n, errors.New("release download exceeds its size limit")
	}
	return n, err
}

type Offer struct {
	Version   string `json:"version"`
	Published string `json:"published"`
	Notes     string `json:"notes"`
	file      File
	signed    string
}

func (c *Client) Check(ctx context.Context, current string) (*Offer, error) {
	if !c.Enabled() {
		return nil, errors.New("updates are not set up in this build")
	}
	if !ValidVersion(current) {
		return nil, errors.New("updates require a release version of pm")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var data, sig strings.Builder
	for _, part := range []struct {
		name  string
		dst   io.Writer
		limit int64
	}{
		{ManifestName, &data, MaxManifest}, {SignatureName, &sig, 256},
	} {
		if _, err := c.read(ctx, "/latest/download/"+part.name, part.dst, part.limit); err != nil {
			return nil, err
		}
	}
	return c.Cached(current, strings.TrimSpace(sig.String())+"\n"+data.String())
}

// Signed returns the exact verified release data for caching between starts.
func (o *Offer) Signed() string {
	if o == nil {
		return ""
	}
	return o.signed
}

// Cached re-verifies a saved offer before it may be used again.
func (c *Client) Cached(current, signed string) (*Offer, error) {
	if signed == "" || !c.Enabled() || !ValidVersion(current) {
		return nil, nil
	}
	key, err := c.config.Key()
	if err != nil {
		return nil, err
	}
	sig, data, _ := strings.Cut(signed, "\n")
	m, err := Verify([]byte(data), []byte(sig), key)
	if err != nil || !newer(m.Version, current) {
		return nil, err
	}
	for _, f := range m.Files {
		if f.OS == runtime.GOOS && f.Arch == runtime.GOARCH {
			return &Offer{Version: m.Version, Published: m.Published, Notes: m.Notes, file: f, signed: signed}, nil
		}
	}
	return nil, errors.New("this release has no download for this platform")
}
