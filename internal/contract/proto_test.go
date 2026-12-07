package contract

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRequestRoundTrip(t *testing.T) {
	req := Request{Seq: 7, Cmd: CmdListsPut, ID: "youtube", Entries: []string{"a.example", "b.example"}}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got Request
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Seq != req.Seq || got.Cmd != req.Cmd || got.ID != req.ID || len(got.Entries) != 2 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
}

func TestStatusJSONFieldNames(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	status := EngineStatus{
		State:      StateOn,
		Backend:    "fake",
		StrategyID: "fake-a",
		StartedAt:  &now,
		AutoStart:  true,
		EnginePID:  1234,
	}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"state", "backend", "strategyId", "startedAt", "autoStart", "enginePid"} {
		if _, ok := raw[field]; !ok {
			t.Fatalf("missing field %q in %s", field, data)
		}
	}
}

func TestErrorResponse(t *testing.T) {
	err := NewError(CodeBusy, "engine %s", "busy")
	resp := err.Response(9)
	if resp.OK || resp.Seq != 9 || resp.Code != CodeBusy {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if ErrorCodeOf(err) != CodeBusy {
		t.Fatalf("unexpected code: %s", ErrorCodeOf(err))
	}
}
