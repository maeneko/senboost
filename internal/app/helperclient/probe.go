package helperclient

import (
	"context"

	"github.com/maeneko/senboost/internal/contract"
)

// ProbeState fetches the helper's auto-strategy probe snapshot.
func (c *Client) ProbeState(ctx context.Context) (contract.ProbeState, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdProbeState})
	if err != nil {
		return contract.ProbeState{}, err
	}
	return derefProbe(resp.Probe), nil
}

// ProbeStart asks the helper to start probing every strategy. The helper
// answers immediately with the running snapshot; progress arrives through
// probe:state watch pushes.
func (c *Client) ProbeStart(ctx context.Context) (contract.ProbeState, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdProbeStart})
	if err != nil {
		return contract.ProbeState{}, err
	}
	return derefProbe(resp.Probe), nil
}

// ProbeCancel asks the helper to cancel the running probe.
func (c *Client) ProbeCancel(ctx context.Context) (contract.ProbeState, error) {
	resp, err := c.Call(ctx, contract.Request{Cmd: contract.CmdProbeCancel})
	if err != nil {
		return contract.ProbeState{}, err
	}
	return derefProbe(resp.Probe), nil
}

func derefProbe(probe *contract.ProbeState) contract.ProbeState {
	if probe == nil {
		return contract.ProbeState{}
	}
	return *probe
}
