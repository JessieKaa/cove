package security

import (
	"errors"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type URLPolicy struct {
	AllowHTTP, AllowMail bool
	MaxLength            int
}

func (p URLPolicy) ValidateWebURL(raw string) (*url.URL, error) {
	invalid := errors.New("invalid or unsupported URL")
	limit := p.MaxLength
	if limit <= 0 {
		limit = 4096
	}
	if len(raw) == 0 || len(raw) > limit || !utf8.ValidString(raw) || strings.TrimSpace(raw) != raw {
		return nil, invalid
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return nil, invalid
		}
	}
	// Escaped controls are dangerous to downstream URL handlers too.
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return nil, invalid
	}
	for _, r := range decoded {
		if unicode.IsControl(r) {
			return nil, invalid
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return nil, invalid
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
		if strings.EqualFold(u.Scheme, "http") && !p.AllowHTTP {
			return nil, invalid
		}
		if u.Hostname() == "" || u.Opaque != "" {
			return nil, invalid
		}
		if _, err := url.ParseRequestURI(raw); err != nil {
			return nil, invalid
		}
	case "mailto":
		if !p.AllowMail || u.Opaque == "" || u.RawQuery != "" || u.Fragment != "" || u.Host != "" {
			return nil, invalid
		}
		addr, err := mail.ParseAddress(u.Opaque)
		if err != nil || addr.Address != u.Opaque || !strings.Contains(u.Opaque, "@") {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	return u, nil
}

func ValidateLocalPath(raw string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", errors.New("invalid path")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("invalid path")
		}
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if _, err = os.Stat(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}
