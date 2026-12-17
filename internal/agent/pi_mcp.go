package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type piMCPConfig map[string]json.RawMessage

func piMCPRead(path string) (map[string]piMCPConfig, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v struct {
		Servers map[string]piMCPConfig `json:"mcpServers"`
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return v.Servers, nil
}
func piMCPTrusted(home, dir string) bool {
	if dir == "" {
		return false
	}
	dir, _ = filepath.Abs(dir)
	if s, e := filepath.EvalSymlinks(dir); e == nil {
		dir = s
	}
	var trust map[string]*bool
	b, e := os.ReadFile(filepath.Join(home, ".pi/agent/trust.json"))
	if e != nil || json.Unmarshal(b, &trust) != nil {
		return false
	}
	for {
		if v := trust[dir]; v != nil {
			return *v
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}
func piMCPString(c piMCPConfig, key string) string {
	var v string
	_ = json.Unmarshal(c[key], &v)
	return v
}
func piMCPConfigured(home, dir string) ([]PiMCPServer, error) {
	base := filepath.Join(home, ".pi/agent/mcp.json")
	global, err := piMCPRead(base)
	if err != nil {
		return nil, err
	}
	if global == nil {
		global = map[string]piMCPConfig{}
	}
	scope := map[string]string{}
	for name := range global {
		scope[name] = "global"
	}
	if piMCPTrusted(home, dir) {
		project, e := piMCPRead(filepath.Join(dir, ".pi/mcp.json"))
		if e != nil {
			return nil, e
		}
		for name, c := range project {
			override := false
			if _, cmd := c["command"]; !cmd {
				if _, url := c["url"]; !url {
					if _, typ := c["type"]; !typ && global[name] != nil {
						merged := piMCPConfig{}
						for k, v := range global[name] {
							merged[k] = v
						}
						for _, k := range []string{"enabled", "exposure", "toolExposure"} {
							if v, ok := c[k]; ok {
								merged[k] = v
							}
						}
						c = merged
						override = true
					}
				}
			}
			global[name] = c
			if !override {
				scope[name] = "project"
			}
		}
	}
	var out []PiMCPServer
	for name, c := range global {
		enabled := true
		if b, ok := c["enabled"]; ok {
			_ = json.Unmarshal(b, &enabled)
		}
		exposure := piMCPString(c, "exposure")
		if exposure == "" {
			exposure = "codemode"
		}
		transport := ""
		if cmd := piMCPString(c, "command"); cmd != "" {
			transport = filepath.Base(cmd)
		} else if u, e := url.Parse(piMCPString(c, "url")); e == nil && u.Host != "" {
			transport = u.Scheme + "://" + u.Host
		}
		state := "configured"
		if !enabled {
			state = "disabled"
		}
		source := base
		if scope[name] == "project" {
			source = filepath.Join(dir, ".pi/mcp.json")
		}
		out = append(out, PiMCPServer{Name: name, Scope: scope[name], Source: source, Enabled: enabled, Exposure: exposure, Transport: transport, State: state})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func piMCPExec(ctx context.Context, dir string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	bin := os.Getenv("COVE_PI_BINARY")
	var err error
	if bin == "" {
		bin, err = ResolveCLI("pi")
		if err != nil {
			return "", "", err
		}
	}
	req := RunRequest{Provider: ProviderPi, WorktreePath: dir}
	cmd, err := newCLIProcess(req, bin, append([]string{"mcp"}, args...), nil)
	if err != nil {
		return "", "", err
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return "", "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.kill() })
	err = cmd.Wait()
	stop()
	text := out.String()
	diagnostic := stderr.String()
	if ctx.Err() != nil {
		return text, diagnostic, ctx.Err()
	}
	if err != nil {
		return text, diagnostic, fmt.Errorf("pi mcp: %w: %s", err, truncateBlock(firstNonEmpty(diagnostic, text), 4000))
	}
	return text, diagnostic, nil
}
func (r *ExecRunner) PiMCPServers(ctx context.Context, dir string, live bool) ([]PiMCPServer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	servers, err := piMCPConfigured(home, dir)
	if err != nil || !live {
		return servers, err
	}
	text, _, runErr := piMCPExec(ctx, dir, "list", "--json")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var data struct {
		Servers []struct {
			Name, Scope, Source, Exposure, Transport, State, Error string
			Enabled                                                *bool
			Tools                                                  []json.RawMessage
		} `json:"servers"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err = json.Unmarshal([]byte(text), &data); err != nil {
		if runErr != nil {
			return nil, runErr
		}
		return nil, fmt.Errorf("pi mcp list: invalid JSON: %w", err)
	}
	byName := map[string]PiMCPServer{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	for _, s := range data.Servers {
		v := byName[s.Name]
		v.Name = s.Name
		if s.Scope != "" {
			v.Scope = s.Scope
		}
		if s.Source != "" {
			v.Source = s.Source
		}
		if s.Exposure != "" {
			v.Exposure = s.Exposure
		}
		if v.Transport == "" && s.Transport != "" {
			if u, err := url.Parse(s.Transport); err == nil && u.Host != "" {
				v.Transport = u.Scheme + "://" + u.Host
			} else if fields := strings.Fields(s.Transport); len(fields) > 0 {
				v.Transport = filepath.Base(fields[0])
			}
		}
		if s.State != "" {
			v.State = s.State
		}
		if s.Enabled != nil {
			v.Enabled = *s.Enabled
		}
		v.Error = s.Error
		for _, raw := range s.Tools {
			var name string
			if json.Unmarshal(raw, &name) != nil {
				var t struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal(raw, &t)
				name = t.Name
			}
			if name != "" {
				v.Tools = append(v.Tools, name)
			}
		}
		byName[v.Name] = v
	}
	servers = nil
	for _, v := range byName {
		servers = append(servers, v)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	if len(data.Errors) > 0 {
		rawErrors, _ := json.Marshal(data.Errors)
		return servers, fmt.Errorf("pi mcp list: %s", truncateBlock(string(rawErrors), 4000))
	}
	return servers, runErr
}
func (r *ExecRunner) PiMCPAction(ctx context.Context, dir string, args ...string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("missing pi mcp action")
	}
	switch strings.ToLower(args[0]) {
	case "add", "remove", "login", "logout":
	default:
		return "", fmt.Errorf("unsupported pi mcp action %q", args[0])
	}
	out, stderr, err := piMCPExec(ctx, dir, args...)
	return out + stderr, err
}
