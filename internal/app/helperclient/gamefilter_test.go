package helperclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// TestSetGameFilterSendsSettings verifies the request carries the full
// GameFilter settings object (not the legacy enabled flag).
func TestSetGameFilterSendsSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("raw unix socket stub test is unix-only")
	}
	t.Setenv("SENBOOST_NO_SPAWN", "1")

	addr := filepath.Join("/tmp", fmt.Sprintf("senboost-gf-%d.sock", time.Now().UnixNano()))
	_ = os.Remove(addr)
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	defer os.Remove(addr)

	requests := make(chan map[string]json.RawMessage, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				dec := json.NewDecoder(bufio.NewReader(c))
				enc := json.NewEncoder(c)
				for {
					var raw map[string]json.RawMessage
					if err := dec.Decode(&raw); err != nil {
						return
					}
					var cmd string
					_ = json.Unmarshal(raw["cmd"], &cmd)
					var seq int64
					_ = json.Unmarshal(raw["seq"], &seq)
					switch cmd {
					case contract.CmdHello:
						_ = enc.Encode(contract.Response{Seq: seq, OK: true, Protocol: contract.ProtocolVersion, HelperVersion: "stub", HelperPID: 1})
					case contract.CmdWatch:
						_ = enc.Encode(contract.Response{Seq: seq, OK: true})
					case contract.CmdGameFilterSet:
						requests <- raw
						settings := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"}
						_ = enc.Encode(contract.Response{Seq: seq, OK: true, Status: &contract.EngineStatus{GameFilter: settings}})
					default:
						_ = enc.Encode(contract.Response{Seq: seq, OK: true})
					}
				}
			}(conn)
		}
	}()

	client := New(addr)
	defer client.Close()

	settings := contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "80,443", UDPRange: "50000-50100"}
	status, err := client.SetGameFilter(context.Background(), settings)
	if err != nil {
		t.Fatalf("SetGameFilter: %v", err)
	}
	if status.GameFilter.Mode != contract.GameFilterTCP {
		t.Fatalf("stub status = %+v", status.GameFilter)
	}

	select {
	case raw := <-requests:
		if _, ok := raw["enabled"]; ok {
			t.Fatalf("legacy enabled field sent: %v", raw)
		}
		gf, ok := raw["gameFilter"]
		if !ok {
			t.Fatalf("gameFilter missing: %v", raw)
		}
		var got contract.GameFilterSettings
		if err := json.Unmarshal(gf, &got); err != nil {
			t.Fatal(err)
		}
		if got != settings {
			t.Fatalf("gameFilter = %+v, want %+v", got, settings)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no gamefilter-set request captured")
	}
}
