module github.com/azylman/aerial/apps/desktop

go 1.27.5

require (
	github.com/azylman/aerial v0.0.0
	github.com/samber/oops v1.23.2
	github.com/stretchr/testify v1.12.1
	github.com/wailsapp/wails/v3 v3.2.0
	golang.org/x/sys v0.51.0
	gopkg.in/yaml.v3 v3.0.1
)

replace github.com/azylman/aerial => ../..

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/coder/websocket v1.8.14 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-ole/go-ole v1.3.0 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/oklog/ulid/v2 v2.1.2 // indirect
	github.com/samber/lo v1.53.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/term v0.49.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
