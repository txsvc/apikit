package oauth

// WithClock and WithDiscoveryTimeout let a test move the registry's clock
// and shorten the time it waits for a discovery document.
var (
	WithClock            = withClock
	WithDiscoveryTimeout = withDiscoveryTimeout
)
