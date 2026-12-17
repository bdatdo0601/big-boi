package model

// FleetEventLink describes an external navigation link attached to a fleet.event.v1 event.
type FleetEventLink struct {
	Rel      string            `json:"rel,omitempty"`
	Provider string            `json:"provider,omitempty"`
	Label    string            `json:"label,omitempty"`
	URL      string            `json:"url,omitempty"`
	AppURLs  map[string]string `json:"app_urls,omitempty"`
}
