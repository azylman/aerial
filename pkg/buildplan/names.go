package buildplan

// BuildServiceName is the canonical Restate Build Virtual Object name.
// Vanadis-restate runs as a single agent-aware instance, so there is exactly
// one Build object namespace.
func BuildServiceName() string {
	return "Build"
}

// BuildRouterServiceName is the canonical Restate BuildRouter service name.
// Vanadis-restate runs as a single agent-aware instance, so there is exactly
// one BuildRouter service.
func BuildRouterServiceName() string {
	return "BuildRouter"
}
