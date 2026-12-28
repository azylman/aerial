package startpage

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"
)

func newGuardedTransport(tlsSkipVerify bool) *http.Transport {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          20,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: defaultRequestTimeout,
	}
	if tlsSkipVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- explicit per-widget opt-in for LAN self-signed certs
	}
	return tr
}

func newGuardedClient(base http.RoundTripper, jar http.CookieJar) *http.Client {
	return &http.Client{
		Transport:     base,
		Timeout:       defaultRequestTimeout,
		Jar:           jar,
		CheckRedirect: stripCrossOriginAuthRedirect,
	}
}

func normalizedOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == schemeHTTPS && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port)
	}
	return scheme + "://" + host
}

func sameOrigin(rawA, rawB string) bool {
	uA, errA := url.Parse(strings.TrimSpace(rawA))
	uB, errB := url.Parse(strings.TrimSpace(rawB))
	if errA != nil || errB != nil || uA.Host == "" || uB.Host == "" {
		return false
	}
	return normalizedOrigin(uA) == normalizedOrigin(uB)
}

func stripCrossOriginAuthRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return oops.In(errDomain).Errorf("startpage: stopped after %d redirects", maxRedirects)
	}
	origin := normalizedOrigin(via[0].URL)
	crossOrigin := normalizedOrigin(req.URL) != origin
	for _, prev := range via[1:] {
		if normalizedOrigin(prev.URL) != origin {
			crossOrigin = true
			break
		}
	}
	if crossOrigin {
		req.Header.Del("Authorization")
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Cookie")
	}
	return nil
}

func readLimitedBody(body io.ReadCloser, limit int64) ([]byte, error) {
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "startpage: failed reading upstream response body")
	}
	if int64(len(data)) > limit {
		return nil, oops.In(errDomain).With("limit_bytes", limit).Errorf("startpage: response body exceeded %d byte limit", limit)
	}
	return data, nil
}

func redactURLError(err error, msg string) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		safeURL := "<invalid-url>"
		if parsed, parseErr := url.Parse(urlErr.URL); parseErr == nil {
			parsed.RawQuery = ""
			parsed.Fragment = ""
			parsed.User = nil
			safeURL = parsed.String()
		}
		return oops.In(errDomain).Wrapf(&url.Error{Op: urlErr.Op, URL: safeURL, Err: urlErr.Err}, "%s", msg)
	}
	return oops.In(errDomain).Wrapf(err, "%s", msg)
}

func appendQueryParams(rawURL string, params map[string]string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", oops.In(errDomain).Errorf("startpage: invalid widget URL")
	}
	if len(params) == 0 {
		return parsed.String(), nil
	}
	q := parsed.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

func applyHeaders(req *http.Request, headers map[string]string, secret string) {
	hasAuth := false
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			hasAuth = true
		}
		req.Header.Set(k, v)
	}
	if !hasAuth && secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
}

func doLimitedRequest(ctx context.Context, client *http.Client, method, rawURL string, body io.Reader, headers map[string]string, secret string) (int, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
	defer cancel()

	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, body)
	if err != nil {
		return 0, nil, oops.In(errDomain).Wrapf(err, "startpage: failed to build request")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	applyHeaders(req, headers, secret)

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, redactURLError(err, "startpage: upstream request failed")
	}
	defer resp.Body.Close()
	data, readErr := readLimitedBody(resp.Body, maxResponseBodyBytes)
	if readErr != nil {
		return resp.StatusCode, nil, readErr
	}
	return resp.StatusCode, data, nil
}

func dotPathLookup(root any, path string) (any, bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return root, root != nil
	}
	normalized := strings.ReplaceAll(trimmed, "[", ".")
	normalized = strings.ReplaceAll(normalized, "]", "")
	parts := strings.Split(normalized, ".")
	cur := root
	for _, part := range parts {
		if part == "" {
			continue
		}
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[part]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func asFloat64(val any) (float64, bool) {
	switch v := val.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func formatScalarString(val any) string {
	if f, ok := val.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(val)
}

func formatBytesValue(b float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	val := b
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func formatNumberValue(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func formatDateValue(val any, style string) string {
	s := strings.TrimSpace(fmt.Sprint(val))
	if s == "" {
		return ""
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"}
	var parsed time.Time
	var ok bool
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			parsed = t
			ok = true
			break
		}
	}
	if !ok {
		return s
	}
	if strings.EqualFold(style, "short") {
		return parsed.Format("Jan 2")
	}
	return parsed.Format("Jan 2, 2006 15:04")
}

func thresholdTone(val any, warnAbove, critAbove *float64) string {
	if warnAbove == nil && critAbove == nil {
		return ""
	}
	f, ok := asFloat64(val)
	if !ok {
		return ""
	}
	if critAbove != nil && f >= *critAbove {
		return "crit"
	}
	if warnAbove != nil && f >= *warnAbove {
		return "warn"
	}
	return "ok"
}

func formatMappedValue(val any, m FieldMapping) (string, string) {
	if val == nil {
		return "—", ""
	}
	var out string
	switch strings.ToLower(strings.TrimSpace(m.Format)) {
	case "number":
		if f, ok := asFloat64(val); ok {
			out = formatNumberValue(f)
		} else {
			out = fmt.Sprint(val)
		}
	case "percent":
		if f, ok := asFloat64(val); ok {
			out = formatNumberValue(f) + "%"
		} else {
			out = fmt.Sprint(val)
		}
	case "bytes":
		if f, ok := asFloat64(val); ok {
			out = formatBytesValue(f)
		} else {
			out = fmt.Sprint(val)
		}
	case "date":
		out = formatDateValue(val, m.DateStyle)
	default:
		out = strings.TrimSpace(formatScalarString(val))
	}
	if unit := strings.TrimSpace(m.Unit); unit != "" && out != "" && out != "—" {
		out = out + " " + unit
	}
	return out, thresholdTone(val, m.WarnAbove, m.CritAbove)
}

func fetchJSONAPI(ctx context.Context, client *http.Client, w WidgetConfig, secret string) (WidgetResult, error) {
	targetURL, err := appendQueryParams(w.URL, w.Parameters)
	if err != nil {
		return WidgetResult{Type: WidgetTypeJSONAPI, Status: statusError, Error: errMsgInvalidURL}, err
	}
	code, data, err := doLimitedRequest(ctx, client, http.MethodGet, targetURL, http.NoBody, w.Headers, secret)
	if err != nil {
		return WidgetResult{Type: WidgetTypeJSONAPI, Status: statusError, Error: errMsgRequestFailed}, err
	}
	if code < 200 || code >= 300 {
		return WidgetResult{Type: WidgetTypeJSONAPI, Status: statusError, Error: fmt.Sprintf("HTTP %d", code)}, oops.In(errDomain).With("status_code", code).Errorf("startpage: json_api returned HTTP %d", code)
	}
	var payload any
	if err := json.Unmarshal(data, &payload); err != nil {
		return WidgetResult{Type: WidgetTypeJSONAPI, Status: statusError, Error: "invalid JSON"}, oops.In(errDomain).Wrapf(err, "startpage: failed to decode json_api response")
	}
	rows := make([]WidgetRow, 0, len(w.Mappings))
	for _, m := range w.Mappings {
		val, _ := dotPathLookup(payload, m.Field)
		formatted, tone := formatMappedValue(val, m)
		label := strings.TrimSpace(m.Label)
		if label == "" {
			label = m.Field
		}
		rows = append(rows, WidgetRow{Label: label, Value: formatted, Tone: tone})
	}
	return WidgetResult{Type: WidgetTypeJSONAPI, Status: "ok", Rows: rows}, nil
}

func probeHealth(ctx context.Context, client *http.Client, healthURL string) (HealthResult, error) {
	targetURL, err := appendQueryParams(healthURL, nil)
	if err != nil {
		return HealthResult{Status: statusDown, Error: "invalid health URL"}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		return HealthResult{Status: statusDown, Error: "invalid health URL"}, oops.In(errDomain).Wrapf(err, "startpage: failed to build health request")
	}

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{Status: statusDown, LatencyMs: latency, Error: "unreachable"}, redactURLError(err, "startpage: health probe failed")
	}
	defer resp.Body.Close()
	if _, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 32*1024)); copyErr != nil {
		return HealthResult{Status: statusDown, StatusCode: resp.StatusCode, LatencyMs: latency, Error: "read failed"}, oops.In(errDomain).Wrapf(copyErr, "startpage: failed draining health probe body")
	}
	status := statusDown
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		status = "up"
	}
	return HealthResult{Status: status, StatusCode: resp.StatusCode, LatencyMs: latency}, nil
}

func fetchHomeAssistant(ctx context.Context, client *http.Client, w WidgetConfig, secret string) (WidgetResult, error) {
	base := strings.TrimRight(strings.TrimSpace(w.URL), "/")
	endpoint, err := appendQueryParams(base+"/api/template", nil)
	if err != nil {
		return WidgetResult{Type: WidgetTypeHomeAssistant, Status: statusError, Error: errMsgInvalidURL}, err
	}
	rows := make([]WidgetRow, 0, len(w.Templates))
	for _, tpl := range w.Templates {
		bodyBytes, err := json.Marshal(map[string]string{"template": tpl.Template})
		if err != nil {
			return WidgetResult{Type: WidgetTypeHomeAssistant, Status: statusError, Error: "encode failed"}, oops.In(errDomain).Wrapf(err, "startpage: failed encoding HA template")
		}
		headers := map[string]string{headerContentType: "application/json"}
		code, data, err := doLimitedRequest(ctx, client, http.MethodPost, endpoint, bytes.NewReader(bodyBytes), headers, secret)
		if err != nil {
			return WidgetResult{Type: WidgetTypeHomeAssistant, Status: statusError, Error: errMsgRequestFailed}, err
		}
		if code < 200 || code >= 300 {
			return WidgetResult{Type: WidgetTypeHomeAssistant, Status: statusError, Error: fmt.Sprintf("HTTP %d", code)}, oops.In(errDomain).With("status_code", code).Errorf("startpage: homeassistant returned HTTP %d", code)
		}
		val := strings.TrimSpace(string(data))
		if unit := strings.TrimSpace(tpl.Unit); unit != "" && val != "" {
			val = val + " " + unit
		}
		rows = append(rows, WidgetRow{Label: strings.TrimSpace(tpl.Label), Value: val})
	}
	return WidgetResult{Type: WidgetTypeHomeAssistant, Status: "ok", Rows: rows}, nil
}

func wmoCondition(code int) string {
	switch code {
	case 0:
		return "Clear"
	case 1, 2:
		return "Partly Cloudy"
	case 3:
		return "Overcast"
	case 45, 48:
		return "Fog"
	case 51, 53, 55, 56, 57:
		return "Drizzle"
	case 61, 63, 65, 66, 67:
		return "Rain"
	case 71, 73, 75, 77:
		return "Snow"
	case 80, 81, 82:
		return "Showers"
	case 85, 86:
		return "Snow Showers"
	case 95, 96, 99:
		return "Thunderstorm"
	default:
		return "Unknown"
	}
}

type openMeteoResponse struct {
	Current struct {
		Temperature2m       float64 `json:"temperature_2m"`
		ApparentTemperature float64 `json:"apparent_temperature"`
		WeatherCode         int     `json:"weather_code"`
		WindSpeed10m        float64 `json:"wind_speed_10m"`
	} `json:"current"`
	Daily struct {
		Temperature2mMax []float64 `json:"temperature_2m_max"`
		Temperature2mMin []float64 `json:"temperature_2m_min"`
	} `json:"daily"`
}

func fetchWeather(ctx context.Context, client *http.Client, baseURL string, cfg WeatherConfig) (*WeatherData, error) {
	units := strings.ToLower(strings.TrimSpace(cfg.Units))
	if units != "imperial" {
		units = "metric"
	}
	params := map[string]string{
		"latitude":      strconv.FormatFloat(cfg.Latitude, 'f', 4, 64),
		"longitude":     strconv.FormatFloat(cfg.Longitude, 'f', 4, 64),
		"current":       "temperature_2m,apparent_temperature,weather_code,wind_speed_10m",
		"daily":         "temperature_2m_max,temperature_2m_min",
		"timezone":      "auto",
		"forecast_days": "1",
	}
	if units == "imperial" {
		params["temperature_unit"] = "fahrenheit"
		params["wind_speed_unit"] = "mph"
		params["precipitation_unit"] = "inch"
	}
	endpoint, err := appendQueryParams(strings.TrimRight(baseURL, "/")+"/v1/forecast", params)
	if err != nil {
		return &WeatherData{Status: statusError, Error: "invalid weather URL"}, err
	}
	code, data, err := doLimitedRequest(ctx, client, http.MethodGet, endpoint, http.NoBody, nil, "")
	if err != nil {
		return &WeatherData{Status: statusError, Error: "weather unreachable"}, err
	}
	if code < 200 || code >= 300 {
		return &WeatherData{Status: statusError, Error: fmt.Sprintf("HTTP %d", code)}, oops.In(errDomain).With("status_code", code).Errorf("startpage: weather returned HTTP %d", code)
	}
	var resp openMeteoResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return &WeatherData{Status: statusError, Error: "invalid weather JSON"}, oops.In(errDomain).Wrapf(err, "startpage: failed decoding weather response")
	}
	out := &WeatherData{
		Status:              "ok",
		Temperature:         resp.Current.Temperature2m,
		ApparentTemperature: resp.Current.ApparentTemperature,
		WindSpeed:           resp.Current.WindSpeed10m,
		WeatherCode:         resp.Current.WeatherCode,
		Condition:           wmoCondition(resp.Current.WeatherCode),
		Units:               units,
	}
	if len(resp.Daily.Temperature2mMax) > 0 {
		out.TempHigh = resp.Daily.Temperature2mMax[0]
	}
	if len(resp.Daily.Temperature2mMin) > 0 {
		out.TempLow = resp.Daily.Temperature2mMin[0]
	}
	return out, nil
}

type unifiHealthResponse struct {
	Data []struct {
		Subsystem string  `json:"subsystem"`
		Status    string  `json:"status"`
		NumUser   int     `json:"num_user"`
		Latency   float64 `json:"latency"`
	} `json:"data"`
}

func fetchUniFi(ctx context.Context, transport http.RoundTripper, w WidgetConfig, secret string) (WidgetResult, error) {
	base := strings.TrimRight(strings.TrimSpace(w.URL), "/")
	loginURL, err := appendQueryParams(base+"/api/auth/login", nil)
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: errMsgInvalidURL}, err
	}
	healthURL, err := appendQueryParams(base+"/proxy/network/api/s/default/stat/health", nil)
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: errMsgInvalidURL}, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: "error", Error: "cookie jar failed"}, oops.In(errDomain).Wrapf(err, "startpage: failed creating cookie jar")
	}
	sessionClient := newGuardedClient(transport, jar)

	creds, err := json.Marshal(map[string]string{
		"username": w.Username,
		"password": secret,
	})
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: "encode failed"}, oops.In(errDomain).Wrapf(err, "startpage: failed encoding UniFi login")
	}
	loginCode, _, err := doLimitedRequest(ctx, sessionClient, http.MethodPost, loginURL, bytes.NewReader(creds), map[string]string{headerContentType: "application/json"}, "")
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: "login failed"}, err
	}
	if loginCode < 200 || loginCode >= 300 {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: fmt.Sprintf("auth HTTP %d", loginCode)}, oops.In(errDomain).With("status_code", loginCode).Errorf("startpage: unifi login returned HTTP %d", loginCode)
	}

	code, data, err := doLimitedRequest(ctx, sessionClient, http.MethodGet, healthURL, http.NoBody, nil, "")
	if err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: "health fetch failed"}, err
	}
	if code < 200 || code >= 300 {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: fmt.Sprintf("HTTP %d", code)}, oops.In(errDomain).With("status_code", code).Errorf("startpage: unifi health returned HTTP %d", code)
	}
	var health unifiHealthResponse
	if err := json.Unmarshal(data, &health); err != nil {
		return WidgetResult{Type: WidgetTypeUniFi, Status: statusError, Error: "invalid JSON"}, oops.In(errDomain).Wrapf(err, "startpage: failed decoding UniFi health")
	}
	rows := make([]WidgetRow, 0, len(health.Data))
	for _, sub := range health.Data {
		name := strings.ToUpper(strings.TrimSpace(sub.Subsystem))
		if name == "" {
			continue
		}
		tone := "ok"
		if !strings.EqualFold(sub.Status, "ok") {
			tone = "warn"
		}
		value := sub.Status
		if sub.NumUser > 0 {
			value = fmt.Sprintf("%s (%d clients)", sub.Status, sub.NumUser)
		}
		rows = append(rows, WidgetRow{Label: name, Value: value, Tone: tone})
	}
	return WidgetResult{Type: WidgetTypeUniFi, Status: "ok", Rows: rows}, nil
}

type qnapAuthXML struct {
	AuthPassed int    `xml:"authPassed"`
	AuthSID    string `xml:"authSid"`
}

type qnapSysInfoXML struct {
	DisplayModelName string `xml:"model>displayModelName"`
	ModelName        string `xml:"model>modelName"`
	CPUUsage         string `xml:"func>ownContent>root>cpu_usage"`
	TotalMemory      string `xml:"func>ownContent>root>total_memory"`
	FreeMemory       string `xml:"func>ownContent>root>free_memory"`
	SysTempC         string `xml:"func>ownContent>root>sys_tempc"`
}

func fetchQNAP(ctx context.Context, client *http.Client, w WidgetConfig, secret string) (WidgetResult, error) {
	base := strings.TrimRight(strings.TrimSpace(w.URL), "/")
	loginURL, err := appendQueryParams(base+"/cgi-bin/authLogin.cgi", nil)
	if err != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: errMsgInvalidURL}, err
	}
	encodedPwd := base64.StdEncoding.EncodeToString([]byte(secret))
	form := url.Values{}
	form.Set("user", w.Username)
	form.Set("pwd", encodedPwd)
	loginCode, loginBody, err := doLimitedRequest(ctx, client, http.MethodPost, loginURL, strings.NewReader(form.Encode()), map[string]string{
		headerContentType: "application/x-www-form-urlencoded",
	}, "")
	if err != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "login failed"}, err
	}
	if loginCode < 200 || loginCode >= 300 {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: fmt.Sprintf("auth HTTP %d", loginCode)}, oops.In(errDomain).With("status_code", loginCode).Errorf("startpage: qnap login returned HTTP %d", loginCode)
	}
	var authResp qnapAuthXML
	if unmarshalErr := xml.Unmarshal(loginBody, &authResp); unmarshalErr != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "invalid auth XML"}, oops.In(errDomain).Wrapf(unmarshalErr, "startpage: failed decoding QNAP auth XML")
	}
	if authResp.AuthPassed != 1 || strings.TrimSpace(authResp.AuthSID) == "" {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "auth rejected"}, oops.In(errDomain).Errorf("startpage: qnap authentication rejected")
	}

	statsURL, err := appendQueryParams(base+"/cgi-bin/management/manaRequest.cgi", map[string]string{
		"subfunc":  "sysinfo",
		"hd":       "no",
		"multicpu": "1",
		"sid":      authResp.AuthSID,
	})
	if err != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "invalid stats URL"}, err
	}
	code, statsBody, err := doLimitedRequest(ctx, client, http.MethodGet, statsURL, http.NoBody, nil, "")
	if err != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "stats fetch failed"}, err
	}
	if code < 200 || code >= 300 {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: fmt.Sprintf("HTTP %d", code)}, oops.In(errDomain).With("status_code", code).Errorf("startpage: qnap stats returned HTTP %d", code)
	}
	var sysInfo qnapSysInfoXML
	if unmarshalErr := xml.Unmarshal(statsBody, &sysInfo); unmarshalErr != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "invalid stats XML"}, oops.In(errDomain).Wrapf(unmarshalErr, "startpage: failed decoding QNAP stats XML")
	}
	rows, buildErr := buildQNAPRows(sysInfo)
	if buildErr != nil {
		return WidgetResult{Type: WidgetTypeQNAP, Status: statusError, Error: "missing stats fields"}, buildErr
	}
	return WidgetResult{Type: WidgetTypeQNAP, Status: "ok", Rows: rows}, nil
}

func buildQNAPRows(info qnapSysInfoXML) ([]WidgetRow, error) {
	cpuRaw := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(info.CPUUsage), "%"))
	memTotalRaw := strings.TrimSpace(info.TotalMemory)
	if cpuRaw == "" && memTotalRaw == "" {
		return nil, oops.In(errDomain).Errorf("startpage: qnap sysinfo response missing expected cpu_usage and total_memory fields")
	}

	rows := make([]WidgetRow, 0, 4)
	model := strings.TrimSpace(info.DisplayModelName)
	if model == "" {
		model = strings.TrimSpace(info.ModelName)
	}
	if model != "" {
		rows = append(rows, WidgetRow{Label: "Model", Value: model})
	}
	if cpuRaw != "" {
		if cpuVal, err := strconv.ParseFloat(cpuRaw, 64); err == nil {
			rows = append(rows, WidgetRow{Label: "CPU", Value: fmt.Sprintf("%.0f%%", cpuVal)})
		}
	}
	totalMem, totalErr := strconv.ParseFloat(memTotalRaw, 64)
	freeMem, freeErr := strconv.ParseFloat(strings.TrimSpace(info.FreeMemory), 64)
	if totalErr == nil && freeErr == nil && totalMem > 0 {
		usedPct := ((totalMem - freeMem) / totalMem) * 100
		if usedPct < 0 {
			usedPct = 0
		}
		rows = append(rows, WidgetRow{Label: "Memory", Value: fmt.Sprintf("%.0f%%", usedPct)})
	}
	if tempStr := strings.TrimSpace(info.SysTempC); tempStr != "" {
		if tempC, err := strconv.Atoi(tempStr); err == nil && tempC > 0 {
			rows = append(rows, WidgetRow{Label: "Temp", Value: fmt.Sprintf("%d C", tempC)})
		}
	}
	return rows, nil
}
