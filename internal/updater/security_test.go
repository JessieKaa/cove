package updater

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestStrictChecksumEntries(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, input := range []string{
		"", sum + "  other.zip\n", sum + "  app.zip\n" + sum + " *app.zip\n",
		sum + "  dir/app.zip\n", sum + "  app.zip extra\n", strings.Repeat("z", 64) + "  app.zip\n",
	} {
		if _, ok := ParseSHA256Sums(input, "app.zip"); ok {
			t.Errorf("accepted %q", input)
		}
	}
	if got, ok := ParseSHA256Sums(sum+" *app.zip\n", "app.zip"); !ok || got != sum {
		t.Fatal("valid checksum rejected")
	}
}

func TestMissingChecksumRejectedBeforeNetwork(t *testing.T) {
	_, err := NewClient().DownloadAndVerify(context.Background(), &Release{AssetName: "app.zip", AssetURL: "https://github.com/file"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("missing checksum: %v", err)
	}
}

func TestUpdateURLPolicy(t *testing.T) {
	for _, raw := range []string{"http://github.com/a", "https://github.com.evil.test/a", "https://user@github.com/a", "https://github.com:443/a", "file:///a"} {
		u, err := url.Parse(raw)
		if err == nil && validateAssetURL(u) == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"https://github.com/a", "https://release-assets.githubusercontent.com/a"} {
		u, _ := url.Parse(raw)
		if err := validateAssetURL(u); err != nil {
			t.Errorf("rejected %q: %v", raw, err)
		}
	}
	c := assetHTTPClient(&http.Client{})
	from, _ := http.NewRequest("GET", "https://github.com/a", nil)
	for _, dest := range []string{"http://github.com/b", "https://evil.test/b"} {
		req, _ := http.NewRequest("GET", dest, nil)
		if c.CheckRedirect(req, []*http.Request{from}) == nil {
			t.Errorf("accepted redirect to %s", dest)
		}
	}
	via := make([]*http.Request, 6)
	for i := range via {
		via[i] = from
	}
	if c.CheckRedirect(from, via) == nil {
		t.Error("accepted too many redirects")
	}
}

func TestStrictSemver(t *testing.T) {
	for _, v := range []string{"1.2", "1.2.3-", "1.2.3+a..b", "1.2.3-01", "01.2.3", "1.2.3-foo_", " 1.2.3"} {
		if parseSemver(v).valid {
			t.Errorf("accepted %q", v)
		}
	}
	if CompareVersions("1.2.3+abc", "1.2.3+def") != 0 {
		t.Fatal("metadata changed ordering")
	}
	if CompareVersions("1.2.3-999999999999999999999", "1.2.3-1000000000000000000000") >= 0 {
		t.Fatal("numeric ordering")
	}
}
