package oauthbroker

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/httpkit"
)

const (
	pkceStateTTL             = 10 * time.Minute
	pkceRandomBytes          = 32
	stateCookiePrefix        = "oauth_state_"
	oauthStatusPath          = "/oauth/status"
	oauthPathPrefix          = "/oauth/"
	oauthActionStart         = "start"
	errUnknownOAuth2Provider = "unknown oauth2 provider"
)

var (
	startConfirmationTmpl = template.Must(template.New("start").Parse(
		`<!doctype html><html><head><meta charset="utf-8"><title>Authorize {{.Name}}</title></head><body><h1>Authorize {{.Name}}</h1><form method="POST" action="/oauth/{{.Path}}/start"><button type="submit">Continue to {{.Name}}</button></form></body></html>`,
	))
	callbackSuccessTmpl = template.Must(template.New("success").Parse(
		`<!doctype html><html><head><meta charset="utf-8"><title>Connected</title></head><body><h1>{{.}} connected</h1><p>Authorization complete. You may close this window.</p></body></html>`,
	))
	callbackErrorTmpl = template.Must(template.New("error").Parse(
		`<!doctype html><html><head><meta charset="utf-8"><title>Authorization Failed</title></head><body><h1>Authorization failed</h1><p>{{.}}</p></body></html>`,
	))
)

// OAuthHandler serves the LAN-only OAuth2 browser routes:
// GET /oauth/status, GET/POST /oauth/{provider}/start,
// GET/POST /oauth/{provider}/{account}/start, and GET /oauth/{provider}/callback.
func OAuthHandler(broker *Broker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == oauthStatusPath {
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			handleOAuthStatus(w, r, broker)
			return
		}

		provider, account, action, ok := parseOAuthPath(r.URL.Path)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}

		switch action {
		case oauthActionStart:
			switch r.Method {
			case http.MethodGet:
				handleOAuthStartConfirm(w, broker, provider, account)
			case http.MethodPost:
				handleOAuthStartPost(w, r, broker, provider, account)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		case "callback":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			handleOAuthCallback(w, r, broker, provider)
		default:
			writeJSONError(w, http.StatusNotFound, "not found")
		}
	})
}

func parseOAuthPath(p string) (provider, account, action string, ok bool) {
	if !strings.HasPrefix(p, oauthPathPrefix) {
		return "", "", "", false
	}
	rest := strings.TrimPrefix(p, oauthPathPrefix)
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 2:
		if parts[0] == "" || parts[1] == "" {
			return "", "", "", false
		}
		if parts[1] == oauthActionStart {
			return parts[0], DefaultAccount, oauthActionStart, true
		}
		return parts[0], "", parts[1], true
	case 3:
		if parts[0] == "" || parts[1] == "" || parts[2] != oauthActionStart {
			return "", "", "", false
		}
		return parts[0], parts[1], oauthActionStart, true
	default:
		return "", "", "", false
	}
}

func handleOAuthStatus(w http.ResponseWriter, r *http.Request, broker *Broker) {
	statuses, err := broker.Status(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to load oauth status")
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{"providers": statuses})
}

func handleOAuthStartConfirm(w http.ResponseWriter, broker *Broker, provider, account string) {
	_, pc, acc, err := broker.lookupProviderAccount(provider, account)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeJSONError(w, http.StatusNotFound, errUnknownOAuth2Provider)
		return
	}
	if broker.store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "oauth store unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	displayName := provider
	actionPath := url.PathEscape(provider)
	if acc != DefaultAccount {
		displayName = provider + " (" + acc + ")"
		actionPath = url.PathEscape(provider) + "/" + url.PathEscape(acc)
	}
	data := struct {
		Name string
		Path string
	}{
		Name: displayName,
		Path: actionPath,
	}
	if writeErr := startConfirmationTmpl.Execute(w, data); writeErr != nil {
		slog.Debug("oauthbroker: write start confirmation failed", "error", writeErr)
	}
}

func handleOAuthStartPost(w http.ResponseWriter, r *http.Request, broker *Broker, provider, account string) {
	cfg, pc, acc, err := broker.lookupProviderAccount(provider, account)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeJSONError(w, http.StatusNotFound, errUnknownOAuth2Provider)
		return
	}
	if broker.store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "oauth store unavailable")
		return
	}
	if !isSameOrigin(r, cfg.CallbackBaseURL) {
		writeJSONError(w, http.StatusForbidden, "cross-origin oauth start rejected")
		return
	}

	clientID := pc.ResolveClientID(broker.getenv)
	if clientID == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "provider client_id not configured")
		return
	}

	state, err := randomBase64URL(pkceRandomBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to generate state")
		return
	}
	verifier, err := randomBase64URL(pkceRandomBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to generate pkce verifier")
		return
	}

	expiresAt := broker.now().Add(pkceStateTTL)
	if err = broker.store.CreatePKCEState(r.Context(), provider, acc, state, verifier, expiresAt, MaxPendingPKCEStates); err != nil {
		if errors.Is(err, ErrTooManyPKCEStates) {
			writeJSONError(w, http.StatusTooManyRequests, "too many pending authorization flows")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "failed to store pkce state")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     stateCookiePrefix + provider,
		Value:    state,
		Path:     "/oauth/" + url.PathEscape(provider) + "/callback",
		MaxAge:   int(pkceStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	challenge := pkceChallengeS256(verifier)
	redirectURI := strings.TrimRight(cfg.CallbackBaseURL, "/") + "/oauth/" + url.PathEscape(provider) + "/callback"

	authURL, err := url.Parse(pc.AuthURL)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "invalid provider auth_url")
		return
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	if scopes := pc.EffectiveScopes(acc); len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	http.Redirect(w, r, authURL.String(), http.StatusFound)
}

func handleOAuthCallback(w http.ResponseWriter, r *http.Request, broker *Broker, provider string) {
	_, pc, err := broker.lookupProvider(provider)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeJSONError(w, http.StatusNotFound, errUnknownOAuth2Provider)
		return
	}
	if broker.store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "oauth store unavailable")
		return
	}

	if errCode := strings.TrimSpace(r.URL.Query().Get("error")); errCode != "" {
		writeCallbackHTML(w, http.StatusBadRequest, callbackErrorTmpl, sanitizeErrorText(errCode))
		return
	}

	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		writeCallbackHTML(w, http.StatusBadRequest, callbackErrorTmpl, "Missing state or authorization code.")
		return
	}

	cookie, err := r.Cookie(stateCookiePrefix + provider)
	if err != nil || !constantTimeEqual(cookie.Value, state) {
		writeJSONError(w, http.StatusForbidden, "invalid state cookie")
		return
	}

	// Clear the state-binding cookie immediately after verification.
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookiePrefix + provider,
		Value:    "",
		Path:     "/oauth/" + url.PathEscape(provider) + "/callback",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	account, verifier, err := broker.store.ConsumePKCEState(r.Context(), provider, state)
	if err != nil {
		if errors.Is(err, ErrInvalidPKCEState) {
			writeCallbackHTML(w, http.StatusBadRequest, callbackErrorTmpl, "Authorization state expired or already used.")
			return
		}
		writeCallbackHTML(w, http.StatusInternalServerError, callbackErrorTmpl, "Failed to verify authorization state.")
		return
	}

	if _, err := broker.ExchangeAuthCode(r.Context(), provider, account, code, verifier); err != nil {
		writeCallbackHTML(w, http.StatusBadGateway, callbackErrorTmpl, "Token exchange failed.")
		return
	}

	label := provider
	if account != DefaultAccount {
		label = provider + " (" + account + ")"
	}
	writeCallbackHTML(w, http.StatusOK, callbackSuccessTmpl, label)
}

func writeCallbackHTML(w http.ResponseWriter, status int, tmpl *template.Template, arg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, arg); err != nil {
		slog.Debug("oauthbroker: write callback html failed", "error", err)
	}
}

func isSameOrigin(r *http.Request, callbackBaseURL string) bool {
	sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if sfs == "" && origin == "" {
		return false
	}
	if sfs != "" && sfs != "same-origin" {
		return false
	}
	if origin == "" {
		return true
	}
	return originMatchesExpected(origin, callbackBaseURL, r.Host)
}

func originMatchesExpected(origin, callbackBaseURL, reqHost string) bool {
	originURL, err := url.Parse(origin)
	if err != nil || originURL.Host == "" {
		return false
	}
	if expected, err := url.Parse(callbackBaseURL); err == nil && expected.Host != "" {
		if strings.EqualFold(originURL.Scheme, expected.Scheme) && strings.EqualFold(originURL.Host, expected.Host) {
			return true
		}
	}
	return reqHost != "" && strings.EqualFold(originURL.Host, reqHost)
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func randomBase64URL(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
