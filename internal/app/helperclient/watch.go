package helperclient

import (
	"context"

	"github.com/maeneko/senboost/internal/contract"
)

// Status fetches the engine snapshot and recent logs.
func (c *Client) Status(ctx context.Context) (contract.EngineStatus, []string, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdStatus})
	if err != nil {
		return contract.EngineStatus{}, nil, err
	}
	if resp.Status == nil {
		return contract.EngineStatus{}, resp.Logs, nil
	}
	return *resp.Status, resp.Logs, nil
}

// Up starts the engine with strategyID (empty means the configured strategy).
func (c *Client) Up(ctx context.Context, strategyID string) (contract.EngineStatus, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdUp, StrategyID: strategyID})
	if err != nil {
		return contract.EngineStatus{}, err
	}
	return derefStatus(resp.Status), nil
}

// Down stops the engine.
func (c *Client) Down(ctx context.Context) (contract.EngineStatus, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdDown})
	if err != nil {
		return contract.EngineStatus{}, err
	}
	return derefStatus(resp.Status), nil
}

// SetStrategy selects a strategy without starting the engine.
func (c *Client) SetStrategy(ctx context.Context, strategyID string) (contract.EngineStatus, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdSetStrategy, StrategyID: strategyID})
	if err != nil {
		return contract.EngineStatus{}, err
	}
	return derefStatus(resp.Status), nil
}

// SetAutoStart toggles the engine auto-start flag.
func (c *Client) SetAutoStart(ctx context.Context, enabled bool) (contract.EngineStatus, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdAutostartSet, Enabled: enabled})
	if err != nil {
		return contract.EngineStatus{}, err
	}
	return derefStatus(resp.Status), nil
}

// SetGameFilter applies Flowseal's Game Filter mode and port ranges.
func (c *Client) SetGameFilter(ctx context.Context, settings contract.GameFilterSettings) (contract.EngineStatus, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdGameFilterSet, GameFilter: &settings})
	if err != nil {
		return contract.EngineStatus{}, err
	}
	return derefStatus(resp.Status), nil
}

// Lists returns all builtin and user lists.
func (c *Client) Lists(ctx context.Context) ([]contract.List, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdListsGet})
	if err != nil {
		return nil, err
	}
	return resp.Lists, nil
}

// SaveList stores entries for a list. Empty entries on a builtin list restore
// its default entries.
func (c *Client) SaveList(ctx context.Context, id string, entries []string) ([]contract.List, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdListsPut, ID: id, Entries: entries})
	if err != nil {
		return nil, err
	}
	return resp.Lists, nil
}

// Shutdown asks the helper server to stop. The helper acknowledges first and
// exits right after, releasing its binary so uninstall can remove it.
func (c *Client) Shutdown(ctx context.Context) error {
	_, err := c.Call(ctx, contract.Request{Cmd: contract.CmdShutdown})
	return err
}

// ShutdownIfConnected asks an already connected helper to stop when the app
// exits. It never dials or spawns: quitting the GUI must not trigger a UAC
// prompt or leave an elevated helper running in the background.
func (c *Client) ShutdownIfConnected(ctx context.Context) {
	if !c.isConnected() {
		return
	}
	_ = c.Shutdown(ctx)
}

// Diagnostics is the payload returned to the home screen's diagnostics panel.
type Diagnostics struct {
	Status        contract.EngineStatus `json:"status"`
	Logs          []string              `json:"logs"`
	Link          contract.LinkState    `json:"link"`
	Socket        string                `json:"socket"`
	HelperVersion string                `json:"helperVersion"`
}

// Diagnostics collects status, logs and link state in one call.
func (c *Client) Diagnostics(ctx context.Context) Diagnostics {
	status, logs, err := c.Status(ctx)
	if err != nil && len(logs) == 0 {
		status = contract.EngineStatus{State: contract.StateError, Backend: "unknown", Error: err.Error()}
	}
	link := c.Link()
	return Diagnostics{
		Status:        status,
		Logs:          logs,
		Link:          link,
		Socket:        c.addr,
		HelperVersion: link.HelperVersion,
	}
}

func derefStatus(status *contract.EngineStatus) contract.EngineStatus {
	if status == nil {
		return contract.EngineStatus{}
	}
	return *status
}
