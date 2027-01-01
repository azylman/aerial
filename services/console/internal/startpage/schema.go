package startpage

import "time"

// errDomain is the oops domain for errors raised by this package.
const errDomain = "console.startpage"

// DefaultConfigPath is the default path for the optional user startpage YAML overlay.
const DefaultConfigPath = "/config/startpage/startpage.yaml"

const (
	WidgetTypeJSONAPI         = "json_api"
	WidgetTypeHomeAssistant   = "homeassistant"
	WidgetTypeUniFi           = "unifi"
	WidgetTypeQNAP            = "qnap"
	WidgetTypeWeather         = "weather"
	WidgetTypeGlanceCustomAPI = "glance_custom_api"

	schemeHTTPS         = "https"
	statusError         = "error"
	statusDown          = "down"
	errMsgInvalidURL    = "invalid URL"
	errMsgRequestFailed = "request failed"
	headerContentType   = "Content-Type"
)

const (
	maxResponseBodyBytes  int64 = 1 << 20   // 1 MiB
	maxGlanceRawHTMLBytes       = 256 << 10 // 256 KiB
	maxGlanceHTMLBytes          = 64 << 10  // 64 KiB
	maxSubrequests              = 5
	maxRedirects                = 5
	defaultRequestTimeout       = 4 * time.Second
	sharedFetchTimeout          = 15 * time.Second
	defaultWidgetTTL            = 60 * time.Second
	minWidgetTTL                = 10 * time.Second
	maxWidgetTTL                = 3600 * time.Second
	defaultHealthTTL            = 30 * time.Second
	defaultWeatherTTL           = 5 * time.Minute
	defaultWeatherBaseURL       = "https://api.open-meteo.com"
)

// Config is the declarative YAML schema for startpage/startpage.yaml.
type Config struct {
	Title     string                `yaml:"title"`
	Weather   *WeatherConfig        `yaml:"weather"`
	Groups    []GroupConfig         `yaml:"groups"`
	Bookmarks []BookmarkGroupConfig `yaml:"bookmarks"`
}

// WeatherConfig configures the Open-Meteo weather summary widget.
type WeatherConfig struct {
	Latitude  float64 `yaml:"latitude"`
	Longitude float64 `yaml:"longitude"`
	Units     string  `yaml:"units"`
}

// GroupConfig represents a logical group of dashboard cards.
type GroupConfig struct {
	Name    string       `yaml:"name"`
	Order   int          `yaml:"order"`
	Hidden  bool         `yaml:"hidden"`
	Columns int          `yaml:"columns"`
	Items   []CardConfig `yaml:"items"`
}

// CardConfig defines a single dashboard card and optional health/widget integration.
type CardConfig struct {
	Name        string        `yaml:"name"`
	Href        string        `yaml:"href"`
	Icon        string        `yaml:"icon"`
	Description string        `yaml:"description"`
	Hidden      bool          `yaml:"hidden"`
	HealthURL   string        `yaml:"health_url"`
	Widget      *WidgetConfig `yaml:"widget"`
}

// WidgetConfig configures one of the supported server-side widget adapters.
type WidgetConfig struct {
	Type                  string             `yaml:"type"`
	URL                   string             `yaml:"url"`
	RefreshSeconds        int                `yaml:"refresh_seconds"`
	TLSInsecureSkipVerify bool               `yaml:"tls_insecure_skip_verify"`
	SecretRef             string             `yaml:"secret_ref"`
	Username              string             `yaml:"username"`
	Mappings              []FieldMapping     `yaml:"mappings"`
	Templates             []HATemplate       `yaml:"templates"`
	Method                string             `yaml:"method"`
	Headers               map[string]string  `yaml:"headers"`
	Parameters            map[string]string  `yaml:"parameters"`
	Subrequests           []SubrequestConfig `yaml:"subrequests"`
	Template              string             `yaml:"template"`
	Cache                 string             `yaml:"cache"`
}

// FieldMapping describes how to extract and format a value from a json_api widget response.
type FieldMapping struct {
	Field     string   `yaml:"field"`
	Label     string   `yaml:"label"`
	Format    string   `yaml:"format"`
	DateStyle string   `yaml:"date_style"`
	Unit      string   `yaml:"unit"`
	WarnAbove *float64 `yaml:"warn_above"`
	CritAbove *float64 `yaml:"crit_above"`
}

// HATemplate defines a Home Assistant Jinja2 template rendered via POST /api/template.
type HATemplate struct {
	Label    string `yaml:"label"`
	Template string `yaml:"template"`
	Unit     string `yaml:"unit"`
}

// SubrequestConfig defines an auxiliary HTTP request for a glance_custom_api widget.
type SubrequestConfig struct {
	Name       string            `yaml:"name"`
	URL        string            `yaml:"url"`
	Method     string            `yaml:"method"`
	SecretRef  string            `yaml:"secret_ref"`
	Headers    map[string]string `yaml:"headers"`
	Parameters map[string]string `yaml:"parameters"`
}

// BookmarkGroupConfig represents a group of compact bookmark links.
type BookmarkGroupConfig struct {
	Name   string               `yaml:"name"`
	Order  int                  `yaml:"order"`
	Hidden bool                 `yaml:"hidden"`
	Items  []BookmarkItemConfig `yaml:"items"`
}

// BookmarkItemConfig defines a single bookmark entry.
type BookmarkItemConfig struct {
	Name        string `yaml:"name"`
	Abbr        string `yaml:"abbr"`
	Href        string `yaml:"href"`
	Icon        string `yaml:"icon"`
	Description string `yaml:"description"`
	Hidden      bool   `yaml:"hidden"`
}

// PublicConfig is the sanitized configuration returned by GET /api/startpage.
// It intentionally excludes secret references, credentials, headers, and backend URLs.
type PublicConfig struct {
	Title          string                `json:"title"`
	WeatherEnabled bool                  `json:"weather_enabled"`
	Groups         []PublicGroup         `json:"groups"`
	Bookmarks      []PublicBookmarkGroup `json:"bookmarks"`
}

// PublicGroup is a sanitized group entry for the frontend.
type PublicGroup struct {
	Name    string       `json:"name"`
	Order   int          `json:"order"`
	Columns int          `json:"columns"`
	Items   []PublicCard `json:"items"`
}

// PublicCard is a sanitized card entry for the frontend.
type PublicCard struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Href           string `json:"href"`
	Icon           string `json:"icon,omitempty"`
	Description    string `json:"description,omitempty"`
	HasHealth      bool   `json:"has_health"`
	WidgetType     string `json:"widget_type,omitempty"`
	RefreshSeconds int    `json:"refresh_seconds,omitempty"`
}

// PublicBookmarkGroup is a sanitized bookmark group for the frontend.
type PublicBookmarkGroup struct {
	Name  string               `json:"name"`
	Order int                  `json:"order"`
	Items []PublicBookmarkItem `json:"items"`
}

// PublicBookmarkItem is a sanitized bookmark item for the frontend.
type PublicBookmarkItem struct {
	Name        string `json:"name"`
	Abbr        string `json:"abbr,omitempty"`
	Href        string `json:"href"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
}

// WidgetsResponse is the payload returned by GET /api/startpage/widgets.
type WidgetsResponse struct {
	FetchedAt time.Time               `json:"fetched_at"`
	Weather   *WeatherData            `json:"weather,omitempty"`
	Health    map[string]HealthResult `json:"health"`
	Widgets   map[string]WidgetResult `json:"widgets"`
}

// WeatherData holds current conditions and daily extremes from Open-Meteo.
type WeatherData struct {
	Status              string  `json:"status"`
	Error               string  `json:"error,omitempty"`
	Temperature         float64 `json:"temperature"`
	ApparentTemperature float64 `json:"apparent_temperature"`
	TempHigh            float64 `json:"temp_high"`
	TempLow             float64 `json:"temp_low"`
	WindSpeed           float64 `json:"wind_speed"`
	WeatherCode         int     `json:"weather_code"`
	Condition           string  `json:"condition"`
	Units               string  `json:"units"`
}

// HealthResult reports the outcome of a server-side HTTP health probe.
type HealthResult struct {
	Status     string `json:"status"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// WidgetResult holds the rendered output of a single card widget.
type WidgetResult struct {
	Type   string      `json:"type"`
	Status string      `json:"status"`
	Error  string      `json:"error,omitempty"`
	Rows   []WidgetRow `json:"rows,omitempty"`
	HTML   string      `json:"html,omitempty"`
}

// WidgetRow is a structured key-value row rendered by native widget adapters.
type WidgetRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}
