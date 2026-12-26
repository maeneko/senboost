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
	if got.GameFilter != nil {
		t.Fatalf("empty gameFilter should be omitted: %+v", got.GameFilter)
	}
}

func TestRequestGameFilterRoundTrip(t *testing.T) {
	settings := GameFilterSettings{Mode: GameFilterTCP, TCPRange: "1024-65535", UDPRange: "20000-30000"}
	req := Request{Seq: 8, Cmd: CmdGameFilterSet, GameFilter: &settings}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["gameFilter"]; !ok {
		t.Fatalf("gameFilter missing from request: %s", data)
	}
	if _, ok := raw["enabled"]; ok {
		t.Fatalf("enabled should not be set for gamefilter-set: %s", data)
	}
	var got Request
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.GameFilter == nil || *got.GameFilter != settings {
		t.Fatalf("gameFilter roundtrip = %+v, want %+v", got.GameFilter, settings)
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
		GameFilter: GameFilterSettings{Mode: GameFilterTCPUDP, TCPRange: DefaultGameFilterPorts, UDPRange: DefaultGameFilterPorts},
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
	for _, field := range []string{"state", "backend", "strategyId", "startedAt", "autoStart", "gameFilter", "enginePid"} {
		if _, ok := raw[field]; !ok {
			t.Fatalf("missing field %q in %s", field, data)
		}
	}
	shape, err := json.Marshal(raw["gameFilter"])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"mode":"tcp-udp","tcpRange":"1024-65535","udpRange":"1024-65535"}`
	if string(shape) != want {
		t.Fatalf("gameFilter = %s, want %s", shape, want)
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
