// Package version holds API, gateway, and build version metadata.
package version

// Version is the nest software version. Builds override it with
// -ldflags "-X github.com/huginn/huginn-nest/internal/version.Version=...".
var Version = "dev"

const (
	// APIVersion is the REST API version served under /api/.
	APIVersion = "v1"
	// GatewayVersion is the WebSocket gateway version.
	GatewayVersion = "v1"
)
