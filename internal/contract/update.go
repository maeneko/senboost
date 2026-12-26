package contract

// UpdateStatus is the lifecycle state of the in-app updater.
type UpdateStatus string

const (
	UpdateIdle        UpdateStatus = "idle"
	UpdateChecking    UpdateStatus = "checking"
	UpdateUpToDate    UpdateStatus = "uptodate"
	UpdateAvailable   UpdateStatus = "available"
	UpdateDownloading UpdateStatus = "downloading"
	UpdateReady       UpdateStatus = "ready"
	UpdateInstalling  UpdateStatus = "installing"
	UpdateError       UpdateStatus = "error"
)

// UpdateState is the complete updater snapshot. It is also the payload of the
// update:state event.
type UpdateState struct {
	Status      UpdateStatus `json:"status"`
	Current     string       `json:"current"`
	Latest      string       `json:"latest,omitempty"`
	ReleaseURL  string       `json:"releaseUrl,omitempty"`
	PublishedAt string       `json:"publishedAt,omitempty"`
	Notes       string       `json:"notes,omitempty"`
	CheckedAt   string       `json:"checkedAt,omitempty"`
	AssetName   string       `json:"assetName,omitempty"`
	AssetSize   int64        `json:"assetSize,omitempty"`
	Downloaded  int64        `json:"downloaded,omitempty"`
	Percent     int          `json:"percent"`
	CanInstall  bool         `json:"canInstall"`
	Code        Code         `json:"code,omitempty"`
	Message     string       `json:"message,omitempty"`
}
