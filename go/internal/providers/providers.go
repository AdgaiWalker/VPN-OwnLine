package providers

import "context"

type DiscoveredInstance struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	PublicIP string `json:"public_ip"`
	Region   string `json:"region"`
	Product  string `json:"product"` // lighthouse | cvm | generic
}

// CloudProvider defines read-only discovery and quota retrieval boundaries.
type CloudProvider interface {
	Name() string
	ListInstances(ctx context.Context) ([]DiscoveredInstance, error)
}
