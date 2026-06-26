package protocol

const (
	CatalogListRequestType  = "catalog.list.request"
	CatalogListResponseType = "catalog.list.response"
	CatalogErrorType        = "catalog.error"
	CatalogListDefaultLimit = 100
)

type CatalogListRequestPayload struct {
	Path  string `json:"path"`
	Limit int    `json:"limit"`
}

type PlaybackProfile struct {
	RequiresTranscode    bool   `json:"requires_transcode"`
	PreferredDelivery    string `json:"preferred_delivery"`
	EstimatedBitrateKbps int    `json:"estimated_bitrate_kbps"`
}

type CatalogItem struct {
	MediaID         string          `json:"media_id"`
	Name            string          `json:"name"`
	Path            string          `json:"path"`
	SizeBytes       int64           `json:"size_bytes"`
	Kind            string          `json:"kind"`
	Container       string          `json:"container"`
	DurationSec     int             `json:"duration_sec"`
	Playable        bool            `json:"playable"`
	PlaybackProfile PlaybackProfile `json:"playback_profile"`
}

type CatalogListResponsePayload struct {
	Items []CatalogItem `json:"items"`
}
