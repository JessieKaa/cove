package updater

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// validateAssetURL permits only GitHub's release hosts. Redirects are checked
// separately so no untrusted response can send the client to an arbitrary host.
func validateAssetURL(u *url.URL) error {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() != "" {
		return fmt.Errorf("invalid update URL")
	}
	h := strings.ToLower(u.Hostname())
	if h != "github.com" && h != "objects.githubusercontent.com" && h != "release-assets.githubusercontent.com" {
		return fmt.Errorf("untrusted update host %q", h)
	}
	return nil
}

func assetHTTPClient(base *http.Client) *http.Client {
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return fmt.Errorf("too many update redirects")
		}
		if err := validateAssetURL(req.URL); err != nil {
			return err
		}
		if len(via) > 0 {
			previous := strings.ToLower(via[len(via)-1].URL.Hostname())
			next := strings.ToLower(req.URL.Hostname())
			if previous != next && previous != "github.com" {
				return fmt.Errorf("cross-host update redirect")
			}
		}
		return nil
	}
	return &c
}
