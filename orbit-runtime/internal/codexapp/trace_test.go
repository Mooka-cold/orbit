package codexapp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceCombinesInterleavedMessageChunks(t *testing.T) {
	c := &traceCollector{}
	for i, p := range []string{`{"threadId":"a","turnId":"b","itemId":"x","delta":"浏览"}`, `{"threadId":"a","turnId":"b","itemId":"y","delta":"另一个"}`, `{"threadId":"a","turnId":"b","itemId":"x","delta":"器"}`} {
		c.add(Event{Seq: int64(i + 1), Method: "item/agentMessage/delta", Params: json.RawMessage(p)})
	}
	if len(c.compact) != 2 || c.compact[0].Method != "orbit/message" || !strings.Contains(string(c.compact[0].Params), "浏览器") {
		t.Fatalf("unmerged messages: %+v", c.compact)
	}
	var archive struct {
		Total     int     `json:"total_events"`
		Truncated bool    `json:"truncated"`
		Events    []Event `json:"events"`
	}
	if err := json.Unmarshal(c.archive(), &archive); err != nil || archive.Total != 3 || archive.Truncated || len(archive.Events) != 3 {
		t.Fatalf("archive: %s %v", c.archive(), err)
	}
}

func TestTraceLimitsAreExplicitAndEarlyLifecycleSurvives(t *testing.T) {
	c := &traceCollector{}
	c.add(Event{Seq: 1, Method: "turn/started", Params: json.RawMessage(`{}`)})
	data, _ := json.Marshal(map[string]string{"threadId": "a", "turnId": "b", "itemId": "x", "delta": strings.Repeat("x", 8192)})
	for i := 0; i < 700; i++ {
		c.add(Event{Seq: int64(i + 2), Method: "item/agentMessage/delta", Params: data})
	}
	c.add(Event{Seq: 702, Method: "turn/completed", Params: json.RawMessage(`{}`)})
	if c.omitted == 0 || c.compactOmitted == 0 || c.compact[0].Method != "turn/started" || c.compact[len(c.compact)-1].Method != "turn/completed" {
		t.Fatal("lost lifecycle or silent truncation")
	}
	if c.bytes > rawTraceLimit || c.compactBytes > compactTraceLimit {
		t.Fatal("unbounded trace")
	}
	var archive map[string]any
	_ = json.Unmarshal(c.archive(), &archive)
	if archive["truncated"] != true || archive["total_events"] != float64(702) {
		t.Fatalf("missing completeness metadata: %v", archive["truncated"])
	}
}
