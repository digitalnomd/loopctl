package executor

// This file parses Claude Code's `--output-format stream-json` line
// protocol. It was built against a real captured sample at
// testdata/stream_sample.jsonl (captured with `claude -p "..."
// --output-format stream-json --verbose` on claude_code_version 2.1.144).
//
// TODO(hackathon): if the `claude` CLI's stream-json format has changed by
// the time you read this, re-capture a fresh sample with the same command
// and diff it against testdata/stream_sample.jsonl, then adjust the
// `case` branches in parseLine below. The defensive default case means a
// format drift will degrade to generic "system" events rather than
// crashing a run, so this is safe to fix incrementally.

import (
	"encoding/json"

	"loopctl/internal/store"
)

// ParsedEvent is a store.Event candidate: kind + a payload that has not
// yet been marshaled to JSON text.
type ParsedEvent struct {
	Kind    string
	Payload map[string]any
}

// LineResult is what parsing a single stream-json line produces.
type LineResult struct {
	Events []ParsedEvent

	// IsFinal is true when this line was the terminal "result" message.
	IsFinal    bool
	CostUSD    float64
	DurationMS int64
	IsError    bool
	FinalText  string
}

// ParseLine parses one line of `claude --output-format stream-json`
// output. It never errors: malformed or unrecognized input is preserved
// as a "system" event carrying the raw line so nothing is silently
// dropped.
func ParseLine(raw []byte) LineResult {
	var env struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return LineResult{Events: []ParsedEvent{{
			Kind: store.EventKindSystem,
			Payload: map[string]any{
				"raw":         string(raw),
				"parse_error": err.Error(),
			},
		}}}
	}

	switch env.Type {
	case "assistant", "user":
		return parseMessageLine(raw, env.Type)
	case "result":
		return parseResultLine(raw)
	default:
		// "system" and anything else (including future/unknown types)
		// pass through verbatim as a system event.
		return LineResult{Events: []ParsedEvent{{
			Kind:    store.EventKindSystem,
			Payload: rawToMap(raw),
		}}}
	}
}

func parseMessageLine(raw []byte, msgType string) LineResult {
	var env struct {
		Message struct {
			Content []json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Message.Content) == 0 {
		return LineResult{Events: []ParsedEvent{{Kind: store.EventKindSystem, Payload: rawToMap(raw)}}}
	}

	var events []ParsedEvent
	for _, block := range env.Message.Content {
		var b struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(block, &b); err != nil {
			events = append(events, ParsedEvent{Kind: store.EventKindSystem, Payload: rawToMap(block)})
			continue
		}
		switch b.Type {
		case "text":
			var t struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(block, &t)
			events = append(events, ParsedEvent{Kind: store.EventKindText, Payload: map[string]any{"text": t.Text}})
		case "tool_use":
			var tu struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Input any    `json:"input"`
			}
			_ = json.Unmarshal(block, &tu)
			events = append(events, ParsedEvent{Kind: store.EventKindToolUse, Payload: map[string]any{
				"id": tu.ID, "name": tu.Name, "input": tu.Input,
			}})
		case "tool_result":
			var tr struct {
				ToolUseID string `json:"tool_use_id"`
				Content   any    `json:"content"`
				IsError   bool   `json:"is_error"`
			}
			_ = json.Unmarshal(block, &tr)
			events = append(events, ParsedEvent{Kind: store.EventKindToolResult, Payload: map[string]any{
				"tool_use_id": tr.ToolUseID, "content": tr.Content, "is_error": tr.IsError,
			}})
		default:
			events = append(events, ParsedEvent{Kind: store.EventKindSystem, Payload: rawToMap(block)})
		}
	}
	if len(events) == 0 {
		events = append(events, ParsedEvent{Kind: store.EventKindSystem, Payload: rawToMap(raw)})
	}
	return LineResult{Events: events}
}

func parseResultLine(raw []byte) LineResult {
	var r struct {
		IsError     bool    `json:"is_error"`
		DurationMS  int64   `json:"duration_ms"`
		Result      string  `json:"result"`
		TotalCostUS float64 `json:"total_cost_usd"`
		Subtype     string  `json:"subtype"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return LineResult{Events: []ParsedEvent{{Kind: store.EventKindSystem, Payload: rawToMap(raw)}}}
	}
	return LineResult{
		Events: []ParsedEvent{{
			Kind: store.EventKindCost,
			Payload: map[string]any{
				"total_cost_usd": r.TotalCostUS,
				"duration_ms":    r.DurationMS,
				"is_error":       r.IsError,
				"subtype":        r.Subtype,
				"result":         r.Result,
			},
		}},
		IsFinal:    true,
		CostUSD:    r.TotalCostUS,
		DurationMS: r.DurationMS,
		IsError:    r.IsError,
		FinalText:  r.Result,
	}
}

func rawToMap(raw []byte) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return map[string]any{"raw": string(raw)}
	}
	return m
}
