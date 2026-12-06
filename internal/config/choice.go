package config

// Choice represents a single choice for a filter option in the overlay.
type Choice struct {
	Label string `json:"-"` // display text in overlay
	Value string `json:"-"` // canonical internal value
}
