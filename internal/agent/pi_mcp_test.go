package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPiMCPConfigTrustAndLive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	dir := filepath.Join(root, "project")
	for _, p := range []string{filepath.Join(home, ".pi/agent"), filepath.Join(dir, ".pi")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	global := `{"mcpServers":{"server":{"url":"https://user:secret@example.com/mcp?token=secret","headers":{"Authorization":"secret"}},"other":{"command":"/usr/bin/npx","args":["secret"]}}}`
	project := `{"mcpServers":{"server":{"enabled":false}}}`
	os.WriteFile(filepath.Join(home, ".pi/agent/mcp.json"), []byte(global), 0600)
	os.WriteFile(filepath.Join(dir, ".pi/mcp.json"), []byte(project), 0600)
	r := NewExecRunner()
	defer r.Close()
	list, err := r.PiMCPServers(context.Background(), dir, false)
	if err != nil || len(list) != 2 || !list[1].Enabled || list[1].Transport != "https://example.com" {
		t.Fatalf("untrusted %+v %v", list, err)
	}
	trust, _ := jsonTrust(dir)
	os.WriteFile(filepath.Join(home, ".pi/agent/trust.json"), trust, 0600)
	list, err = r.PiMCPServers(context.Background(), dir, false)
	if err != nil || list[1].Enabled || list[1].State != "disabled" || strings.Contains(fmt.Sprint(list), "secret") {
		t.Fatalf("trusted %+v %v", list, err)
	}
	bin := filepath.Join(root, "pi")
	script := `#!/bin/sh
if [ "$1 $2 $3" = "mcp list --json" ]; then
 echo '{"servers":[{"name":"server","state":"connected","enabled":true,"tools":[{"name":"one"},"two"]}],"errors":[]}'
else printf '%s\n' "$@"; fi
`
	os.WriteFile(bin, []byte(script), 0700)
	t.Setenv("COVE_PI_BINARY", bin)
	list, err = r.PiMCPServers(context.Background(), dir, true)
	if err != nil || list[1].State != "connected" || len(list[1].Tools) != 2 {
		t.Fatalf("live %+v %v", list, err)
	}
	out, err := r.PiMCPAction(context.Background(), dir, "remove", "server")
	if err != nil || !strings.Contains(out, "server") {
		t.Fatalf("action %q %v", out, err)
	}
	if _, err = r.PiMCPAction(context.Background(), dir, "invalid"); err == nil {
		t.Fatal("accepted unknown action")
	}
}
func jsonTrust(dir string) ([]byte, error) { return json.Marshal(map[string]bool{dir: true}) }
