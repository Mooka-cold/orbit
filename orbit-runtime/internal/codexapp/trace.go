package codexapp

import "encoding/json"

// Raw transport is a bounded diagnostic archive, never the default report.
// Keep the beginning and explicitly report omitted records, rather than silently
// replacing important early events with the last 500 token fragments.
type traceCollector struct {
	raw                          []Event
	bytes, total, omitted        int
	compact                      []Event
	compactBytes, compactOmitted int
	parts                        map[string]int
}

const rawTraceLimit = 2 << 20
const compactTraceLimit = 512 << 10

func (t *traceCollector) add(event Event) {
	t.total++
	encoded, _ := json.Marshal(event)
	if t.bytes+len(encoded) <= rawTraceLimit {
		t.raw = append(t.raw, event)
		t.bytes += len(encoded)
	} else {
		t.omitted++
	}
	var delta struct {
		Thread string `json:"threadId"`
		Turn   string `json:"turnId"`
		Item   string `json:"itemId"`
		Delta  string `json:"delta"`
	}
	if event.Method == "item/agentMessage/delta" && json.Unmarshal(event.Params, &delta) == nil && delta.Item != "" {
		key := delta.Thread + "/" + delta.Turn + "/" + delta.Item
		if t.parts == nil {
			t.parts = map[string]int{}
		}
		// Reserve half the compact budget for lifecycle/tool-completion events.
		if t.compactBytes+len(delta.Delta)+64 > compactTraceLimit/2 {
			t.compactOmitted++
			return
		}
		if idx, ok := t.parts[key]; ok {
			var message map[string]string
			_ = json.Unmarshal(t.compact[idx].Params, &message)
			message["text"] += delta.Delta
			t.compact[idx].Params, _ = json.Marshal(message)
		} else {
			event.Method = "orbit/message"
			event.Params, _ = json.Marshal(map[string]string{"thread_id": delta.Thread, "turn_id": delta.Turn, "item_id": delta.Item, "text": delta.Delta})
			t.parts[key] = len(t.compact)
			t.compact = append(t.compact, event)
		}
		t.compactBytes += len(delta.Delta) + 64
		return
	}
	// Other streaming fragments are available in raw diagnostics; do not put
	// command-output/reasoning fragments into a second default event stream.
	if len(event.Method) >= 6 && event.Method[len(event.Method)-6:] == "/delta" {
		return
	}
	if t.compactBytes+len(encoded) > compactTraceLimit {
		t.compactOmitted++
		return
	}
	t.compact = append(t.compact, event)
	t.compactBytes += len(encoded)
}

func (t *traceCollector) archive() json.RawMessage {
	data, _ := json.Marshal(map[string]any{"schema": "orbit.native-trace/v1", "purpose": "diagnostics_only", "total_events": t.total, "retained_events": len(t.raw), "omitted_events": t.omitted, "truncated": t.omitted > 0, "compact_omitted_events": t.compactOmitted, "events": t.raw})
	return data
}
