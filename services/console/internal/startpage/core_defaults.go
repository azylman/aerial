package startpage

// CoreDefaults returns the built-in generic Aerial Startpage catalog.
// It contains zero private URLs, credentials, or user-specific data.
func CoreDefaults() Config {
	return Config{
		Title: "Aerial",
		Groups: []GroupConfig{
			{
				Name:    "Aerial Core",
				Columns: 3,
				Items: []CardConfig{
					{
						Name:        "Aerial Console",
						Href:        "/console/",
						Icon:        "console",
						Description: "Telemetry, active tasks, memory, schedules, and builds",
					},
					{
						Name:        "Aerial Docs",
						Href:        "/docs/",
						Icon:        "docs",
						Description: "System documentation and architecture guides",
					},
					{
						Name:        "Uptime Status",
						Href:        "/status/",
						Icon:        "status",
						Description: "Service availability and endpoint health checks",
					},
				},
			},
			{
				Name:    "Observability",
				Columns: 3,
				Items: []CardConfig{
					{
						Name:        "Perses",
						Href:        "/perses/",
						Icon:        "perses",
						Description: "Metrics dashboards and cluster observability",
					},
				},
			},
		},
		Bookmarks: []BookmarkGroupConfig{},
	}
}
