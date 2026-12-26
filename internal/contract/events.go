package contract

// Event names used on the helper watch stream and mirrored to the Wails
// frontend. Keep these strings stable: the React screens listen by name and
// the generated bindings use the registered Go payload types.
const (
	EventEngineState   = "engine:state"
	EventEngineLog     = "engine:log"
	EventListsChanged  = "lists:changed"
	EventHelperLink    = "helper:link"
	EventSetupProgress = "setup:progress"
	// EventOpenSetup asks a running app window to switch to the setup /
	// maintenance screen when the installer is launched as a second instance.
	EventOpenSetup = "app:open-setup"
	// EventUpdateState carries every updater transition to the settings screen.
	EventUpdateState = "update:state"
	// EventProbeState carries every auto-strategy probe transition.
	EventProbeState = "probe:state"
)

// LinkState is the payload of helper:link.
type LinkState struct {
	Connected     bool   `json:"connected"`
	Addr          string `json:"addr"`
	HelperVersion string `json:"helperVersion,omitempty"`
	HelperPID     int    `json:"helperPid,omitempty"`
	Error         string `json:"error,omitempty"`
}

// LogBatch is the payload of engine:log. The helper ships one line per push;
// the GUI throttles them into batches of a few dozen lines.
type LogBatch struct {
	Lines []string `json:"lines"`
}

// ListsChanged is the payload of lists:changed.
type ListsChanged struct {
	Lists []List `json:"lists"`
}

// SetupProgress is one line of the helper setup JSONL progress file. The GUI
// reads it and re-emits it as setup:progress.
type SetupProgress struct {
	Step    string `json:"step"`
	Percent int    `json:"percent"`
	Message string `json:"message,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Error   string `json:"error,omitempty"`
}
