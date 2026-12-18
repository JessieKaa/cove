package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// validatedHook is the parsed, authoritative input for a hook event. It is
// deliberately independent of HTTP and does not trust a thread ID in the body.
type validatedHook struct {
	payload     hookPayload
	event       string
	command     string
	inputDigest string
}

// validateHookPayload rejects ambiguous or incomplete events before they can
// affect thread state or create an approval. The caller must separately enforce
// authentication, request size and read deadlines.
func validateHookPayload(body []byte, wait string) (validatedHook, error) {
	var out validatedHook
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return out, err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&out.payload); err != nil {
		return validatedHook{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return validatedHook{}, errors.New("trailing JSON")
	}
	p := out.payload
	if p.HookEventName != "" && p.Event != "" && p.HookEventName != p.Event {
		return validatedHook{}, errors.New("conflicting event names")
	}
	rawEvent := firstNonEmpty(p.HookEventName, p.Event)
	switch {
	case strings.EqualFold(rawEvent, "PreToolUse"):
		out.event = "PreToolUse"
	case strings.EqualFold(rawEvent, "Notification"):
		out.event = "Notification"
	case strings.EqualFold(rawEvent, "Stop"):
		out.event = "Stop"
	default:
		return validatedHook{}, errors.New("invalid event")
	}
	if wait != "" && (wait != "1" || out.event != "PreToolUse") {
		return validatedHook{}, errors.New("invalid wait")
	}
	if out.event != "PreToolUse" {
		return out, nil
	}
	if strings.TrimSpace(p.ToolName) == "" {
		return validatedHook{}, errors.New("missing tool name")
	}
	var input map[string]json.RawMessage
	if len(p.ToolInput) == 0 || json.Unmarshal(p.ToolInput, &input) != nil || input == nil {
		return validatedHook{}, errors.New("tool input must be an object")
	}
	if raw, ok := input["command"]; ok {
		if err := json.Unmarshal(raw, &out.command); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return validatedHook{}, errors.New("invalid command")
		}
	}
	// Presence matters, including an explicitly empty top-level command.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return validatedHook{}, err
	}
	if raw, ok := fields["command"]; ok {
		var top string
		if err := json.Unmarshal(raw, &top); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || top != out.command {
			return validatedHook{}, errors.New("conflicting command")
		}
	}
	var err error
	out.inputDigest, err = ApprovalInputDigest(p.ToolInput)
	if err != nil {
		return validatedHook{}, err
	}
	return out, nil
}

// rejectDuplicateJSONKeys avoids differences between JSON consumers about which
// of two values is authoritative, including within nested tool inputs.
func rejectDuplicateJSONKeys(body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var value func() error
	value = func() error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := make(map[string]struct{})
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok {
					return errors.New("invalid object key")
				}
				if _, exists := seen[name]; exists {
					return errors.New("duplicate object key")
				}
				seen[name] = struct{}{}
				if err := value(); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := value(); err != nil {
					return err
				}
			}
		default:
			return errors.New("unexpected JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
