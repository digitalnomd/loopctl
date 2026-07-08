package executor

import (
	"bufio"
	"os"
	"testing"

	"loopctl/internal/store"
)

func readFixtureLines(t *testing.T, path string) [][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()

	var lines [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		if len(line) == 0 {
			continue
		}
		lines = append(lines, line)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan fixture: %v", err)
	}
	return lines
}

func TestParseLineAgainstCapturedSample(t *testing.T) {
	lines := readFixtureLines(t, "../../testdata/stream_sample.jsonl")
	if len(lines) == 0 {
		t.Fatal("expected fixture to contain lines")
	}

	var allEvents []ParsedEvent
	var final *LineResult
	for _, line := range lines {
		res := ParseLine(line)
		if len(res.Events) == 0 {
			t.Errorf("line produced zero events, want at least one (never drop): %s", line)
		}
		allEvents = append(allEvents, res.Events...)
		if res.IsFinal {
			r := res
			final = &r
		}
	}

	kindCounts := map[string]int{}
	for _, e := range allEvents {
		kindCounts[e.Kind]++
	}

	// system/init line + hook_started line + the unknown synthetic line
	// at the end must all degrade to "system", never fatal.
	if kindCounts[store.EventKindSystem] < 3 {
		t.Errorf("expected at least 3 system events (init, hook_started, unknown-type), got %d (%v)", kindCounts[store.EventKindSystem], kindCounts)
	}
	if kindCounts[store.EventKindText] < 2 {
		t.Errorf("expected at least 2 text events, got %d", kindCounts[store.EventKindText])
	}
	if kindCounts[store.EventKindToolUse] != 1 {
		t.Errorf("expected exactly 1 tool_use event, got %d", kindCounts[store.EventKindToolUse])
	}
	if kindCounts[store.EventKindToolResult] != 1 {
		t.Errorf("expected exactly 1 tool_result event, got %d", kindCounts[store.EventKindToolResult])
	}
	if kindCounts[store.EventKindCost] != 1 {
		t.Errorf("expected exactly 1 cost event, got %d", kindCounts[store.EventKindCost])
	}

	if final == nil {
		t.Fatal("expected exactly one line to be marked IsFinal")
	}
	if final.CostUSD != 0.09943375 {
		t.Errorf("expected cost extraction to yield 0.09943375, got %v", final.CostUSD)
	}
	if final.DurationMS != 6675 {
		t.Errorf("expected duration extraction to yield 6675, got %v", final.DurationMS)
	}
	if final.FinalText != "Output: `hello-world`" {
		t.Errorf("expected final text extraction, got %q", final.FinalText)
	}
	if final.IsError {
		t.Errorf("expected is_error=false on the success sample")
	}
}

func TestParseLineToolUsePayload(t *testing.T) {
	lines := readFixtureLines(t, "../../testdata/stream_sample.jsonl")
	var toolUse *ParsedEvent
	for _, line := range lines {
		res := ParseLine(line)
		for i := range res.Events {
			if res.Events[i].Kind == store.EventKindToolUse {
				toolUse = &res.Events[i]
			}
		}
	}
	if toolUse == nil {
		t.Fatal("expected a tool_use event")
	}
	if toolUse.Payload["name"] != "Bash" {
		t.Errorf("expected tool name Bash, got %v", toolUse.Payload["name"])
	}
	input, ok := toolUse.Payload["input"].(map[string]any)
	if !ok {
		t.Fatalf("expected input to be a map, got %T", toolUse.Payload["input"])
	}
	if input["command"] != "echo hello-world" {
		t.Errorf("expected command echo hello-world, got %v", input["command"])
	}
}

func TestParseLineMalformedJSON(t *testing.T) {
	res := ParseLine([]byte(`{not valid json`))
	if len(res.Events) != 1 || res.Events[0].Kind != store.EventKindSystem {
		t.Fatalf("expected a single system event for malformed JSON, got %+v", res.Events)
	}
	if res.Events[0].Payload["raw"] == nil {
		t.Errorf("expected raw payload to be preserved")
	}
}

func TestParseLineUnknownTypeTolerance(t *testing.T) {
	res := ParseLine([]byte(`{"type":"totally_new_message_kind","foo":"bar"}`))
	if len(res.Events) != 1 || res.Events[0].Kind != store.EventKindSystem {
		t.Fatalf("expected unknown type to degrade to a system event, got %+v", res.Events)
	}
	if res.Events[0].Payload["foo"] != "bar" {
		t.Errorf("expected payload to be preserved verbatim, got %+v", res.Events[0].Payload)
	}
	if res.IsFinal {
		t.Errorf("unknown type should not be treated as final")
	}
}
