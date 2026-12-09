package atproto

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/samber/oops"
)

const (
	errDomain        = "bsky-mcp.atproto"
	chatProxyHeader  = "did:web:api.bsky.chat#bsky_chat"
	postCollection   = "app.bsky.feed.post"
	followCollection = "app.bsky.graph.follow"
	maxPostLength    = 300
	maxBlobBytes     = 1_000_000
	maxPostImages    = 4
	maxResponseSize  = 10 << 20 // 10 MiB
	refreshSkew      = 2 * time.Minute
	defaultSessTTL   = 90 * time.Minute

	fieldType       = "$type"
	fieldRecord     = "record"
	fieldRepo       = "repo"
	fieldCollection = "collection"
	fieldIndex      = "index"
	fieldByteStart  = "byteStart"
	fieldByteEnd    = "byteEnd"
	fieldFeatures   = "features"
	fieldConvoID    = "convoId"
)

var (
	urlPattern     = regexp.MustCompile(`https?://[^\s<>()]+`)
	mentionPattern = regexp.MustCompile(`(?:^|[^a-zA-Z0-9._-])@([a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+)`)
	tagPattern     = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])#([\p{L}\p{N}_][\p{L}\p{N}\p{M}_]{0,63})`)
)

// Client is a thread-safe ATProto XRPC HTTP client bound to a single Bluesky account.
type Client struct {
	basePDS  string
	handle   string
	password string
	http     *http.Client
	now      func() time.Time

	mu   sync.Mutex
	sess *session
}

type session struct {
	did        string
	handle     string
	accessJWT  string
	refreshJWT string
	pdsURL     string
	expiresAt  time.Time
}

// XRPCError represents an error returned by an ATProto XRPC endpoint.
type XRPCError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *XRPCError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("xrpc status %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("xrpc status %d: %s", e.StatusCode, e.Message)
}

// NewClient constructs a new ATProto XRPC client for one account.
func NewClient(pdsURL, handle, appPassword string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{},
			Timeout:   30 * time.Second,
		}
	}
	return &Client{
		basePDS:  strings.TrimRight(strings.TrimSpace(pdsURL), "/"),
		handle:   strings.TrimSpace(handle),
		password: appPassword,
		http:     httpClient,
		now:      time.Now,
	}
}

// Handle returns the configured Bluesky handle for this client.
func (c *Client) Handle() string {
	return c.handle
}

// SessionDID ensures an active session and returns the account DID.
func (c *Client) SessionDID(ctx context.Context) (string, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return "", err
	}
	return sess.did, nil
}

// BlobRef represents an uploaded ATProto blob reference.
type BlobRef struct {
	Type     string            `json:"$type"`
	Ref      map[string]string `json:"ref"`
	MimeType string            `json:"mimeType"`
	Size     int               `json:"size"`
}

// AspectRatio describes image dimensions in pixels for app.bsky.embed.images.
type AspectRatio struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// PostImage describes an image attachment for CreatePost.
type PostImage struct {
	Alt         string       `json:"alt"`
	Image       BlobRef      `json:"image"`
	AspectRatio *AspectRatio `json:"aspectRatio,omitempty"`
}

// CreatePostInput holds parameters for CreatePost.
type CreatePostInput struct {
	Text       string
	ReplyToURI string
	QuoteURI   string
	Images     []PostImage
	Langs      []string
}

// CreatePostOutput is returned by CreatePost.
type CreatePostOutput struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
	URL string `json:"url"`
}

// FollowOutput is returned by Follow.
type FollowOutput struct {
	URI              string `json:"uri"`
	CID              string `json:"cid,omitempty"`
	SubjectDID       string `json:"subject_did"`
	AlreadyFollowing bool   `json:"already_following,omitempty"`
}

// UnfollowOutput is returned by Unfollow.
type UnfollowOutput struct {
	Unfollowed   bool   `json:"unfollowed"`
	URI          string `json:"uri,omitempty"`
	SubjectDID   string `json:"subject_did"`
	NotFollowing bool   `json:"not_following,omitempty"`
}

// SendMessageInput holds parameters for SendMessage.
type SendMessageInput struct {
	Text            string
	ConvoID         string
	RecipientHandle string
	RecipientDID    string
}

// NotificationsResponse models app.bsky.notification.listNotifications.
type NotificationsResponse struct {
	Cursor        string         `json:"cursor,omitempty"`
	Notifications []Notification `json:"notifications"`
}

// Notification represents a single Bluesky notification item.
type Notification struct {
	URI       string          `json:"uri"`
	CID       string          `json:"cid"`
	Author    ActorBasic      `json:"author"`
	Reason    string          `json:"reason"`
	Record    json.RawMessage `json:"record"`
	IndexedAt string          `json:"indexedAt"`
}

// ActorBasic identifies a Bluesky actor.
type ActorBasic struct {
	DID         string `json:"did"`
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName,omitempty"`
}

// ConvoLogResponse models chat.bsky.convo.getLog.
type ConvoLogResponse struct {
	Cursor string          `json:"cursor,omitempty"`
	Logs   []ConvoLogEntry `json:"logs"`
}

// ConvoLogEntry represents one event in chat.bsky.convo.getLog.
type ConvoLogEntry struct {
	Type    string           `json:"$type"`
	Rev     string           `json:"rev"`
	ConvoID string           `json:"convoId"`
	Message *ConvoLogMessage `json:"message,omitempty"`
}

// ConvoLogMessage represents a chat message inside a ConvoLogEntry.
type ConvoLogMessage struct {
	ID     string `json:"id"`
	Rev    string `json:"rev"`
	Text   string `json:"text"`
	SentAt string `json:"sentAt"`
	Sender struct {
		DID string `json:"did"`
	} `json:"sender"`
}

type strongRef struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
}

type sessionResponse struct {
	DID        string `json:"did"`
	Handle     string `json:"handle"`
	AccessJWT  string `json:"accessJwt"`
	RefreshJWT string `json:"refreshJwt"`
	DIDDoc     *struct {
		Service []struct {
			ID              string `json:"id"`
			Type            string `json:"type"`
			ServiceEndpoint string `json:"serviceEndpoint"`
		} `json:"service"`
	} `json:"didDoc,omitempty"`
}

func (c *Client) ensureSession(ctx context.Context) (session, error) {
	return c.acquireSession(ctx, "")
}

func (c *Client) acquireSession(ctx context.Context, failedAccessJWT string) (session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.sess != nil && (failedAccessJWT == "" || c.sess.accessJWT != failedAccessJWT) && c.now().Add(refreshSkew).Before(c.sess.expiresAt) {
		return *c.sess, nil
	}
	if c.sess != nil && c.sess.refreshJWT != "" {
		if refreshed, err := c.refreshSessionLocked(ctx, *c.sess); err == nil {
			c.sess = &refreshed
			return refreshed, nil
		}
	}
	created, err := c.createSessionLocked(ctx)
	if err != nil {
		return session{}, err
	}
	c.sess = &created
	return created, nil
}

func (c *Client) createSessionLocked(ctx context.Context) (session, error) {
	payload, err := json.Marshal(map[string]string{
		"identifier": c.handle,
		"password":   c.password,
	})
	if err != nil {
		return session{}, oops.In(errDomain).Errorf("marshal createSession: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.basePDS+"/xrpc/com.atproto.server.createSession", bytes.NewReader(payload))
	if err != nil {
		return session{}, oops.In(errDomain).Errorf("build createSession request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	body, err := c.doRaw(req)
	if err != nil {
		return session{}, oops.In(errDomain).Errorf("createSession: %w", err)
	}

	return c.parseSessionResponse(body, c.basePDS)
}

func (c *Client) refreshSessionLocked(ctx context.Context, cur session) (session, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cur.pdsURL+"/xrpc/com.atproto.server.refreshSession", http.NoBody)
	if err != nil {
		return session{}, oops.In(errDomain).Errorf("build refreshSession request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+cur.refreshJWT)

	body, err := c.doRaw(req)
	if err != nil {
		return session{}, oops.In(errDomain).Errorf("refreshSession: %w", err)
	}

	return c.parseSessionResponse(body, cur.pdsURL)
}

func (c *Client) parseSessionResponse(body []byte, fallbackPDS string) (session, error) {
	var sr sessionResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		return session{}, oops.In(errDomain).Errorf("decode session response: %w", err)
	}
	if sr.DID == "" || sr.AccessJWT == "" {
		return session{}, oops.In(errDomain).New("session response missing did or accessJwt")
	}
	pds := fallbackPDS
	if sr.DIDDoc != nil {
		for _, svc := range sr.DIDDoc.Service {
			if (svc.ID == "#atproto_pds" || svc.Type == "AtprotoPersonalDataServer") && svc.ServiceEndpoint != "" {
				pds = strings.TrimRight(svc.ServiceEndpoint, "/")
				break
			}
		}
	}
	exp := parseJWTExp(sr.AccessJWT)
	if exp.IsZero() {
		exp = c.now().Add(defaultSessTTL)
	}
	handle := sr.Handle
	if handle == "" {
		handle = c.handle
	}
	return session{
		did:        sr.DID,
		handle:     handle,
		accessJWT:  sr.AccessJWT,
		refreshJWT: sr.RefreshJWT,
		pdsURL:     pds,
		expiresAt:  exp,
	}, nil
}

func parseJWTExp(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0).UTC()
}

func (c *Client) doRaw(req *http.Request) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, oops.In(errDomain).Errorf("read response body: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		var apiErr struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		msg := strings.TrimSpace(string(body))
		if unmarshalErr := json.Unmarshal(body, &apiErr); unmarshalErr == nil && apiErr.Message != "" {
			msg = apiErr.Message
		}
		return nil, &XRPCError{
			StatusCode: resp.StatusCode,
			Code:       apiErr.Error,
			Message:    msg,
		}
	}
	return body, nil
}

func isExpiredTokenError(err error) bool {
	var xe *XRPCError
	if !errors.As(err, &xe) {
		return false
	}
	return xe.StatusCode == http.StatusUnauthorized || xe.Code == "ExpiredToken"
}

func (c *Client) doAuthed(ctx context.Context, method, nsid string, query url.Values, body []byte, contentType string, chatProxy bool) ([]byte, session, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, session{}, err
	}

	respBody, err := c.execAuthed(ctx, sess, method, nsid, query, body, contentType, chatProxy)
	if err != nil && isExpiredTokenError(err) {
		sess, err = c.acquireSession(ctx, sess.accessJWT)
		if err != nil {
			return nil, session{}, err
		}
		respBody, err = c.execAuthed(ctx, sess, method, nsid, query, body, contentType, chatProxy)
	}
	if err != nil {
		return nil, sess, err
	}
	return respBody, sess, nil
}

func (c *Client) execAuthed(ctx context.Context, sess session, method, nsid string, query url.Values, body []byte, contentType string, chatProxy bool) ([]byte, error) {
	endpoint := sess.pdsURL + "/xrpc/" + nsid
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reader io.Reader = http.NoBody
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("build %s request: %w", nsid, err)
	}
	req.Header.Set("Authorization", "Bearer "+sess.accessJWT)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if chatProxy {
		req.Header.Set("Atproto-Proxy", chatProxyHeader)
	}
	return c.doRaw(req)
}

func (c *Client) resolveHandle(ctx context.Context, handle string) (string, error) {
	h := strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if h == "" {
		return "", oops.In(errDomain).New("handle is required")
	}
	if strings.HasPrefix(h, "did:") {
		return h, nil
	}
	q := url.Values{"handle": {h}}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "com.atproto.identity.resolveHandle", q, nil, "", false)
	if err != nil {
		return "", oops.In(errDomain).Errorf("resolveHandle %q: %w", h, err)
	}
	var out struct {
		DID string `json:"did"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", oops.In(errDomain).Errorf("decode resolveHandle: %w", err)
	}
	if out.DID == "" {
		return "", oops.In(errDomain).Errorf("resolveHandle %q: empty did", h)
	}
	return out.DID, nil
}

// NormalizePostURI accepts an AT-URI (at://did/app.bsky.feed.post/rkey) or a bsky.app post URL
// and returns the canonical AT-URI.
func (c *Client) NormalizePostURI(ctx context.Context, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", oops.In(errDomain).New("post uri is required")
	}
	if strings.HasPrefix(s, "at://") {
		return s, nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Host != "bsky.app" && u.Host != "www.bsky.app") {
		return "", oops.In(errDomain).Errorf("unsupported post uri %q: expected at:// URI or bsky.app post URL", raw)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "profile" || parts[2] != "post" || parts[1] == "" || parts[3] == "" {
		return "", oops.In(errDomain).Errorf("invalid bsky.app post URL %q", raw)
	}
	did, err := c.resolveHandle(ctx, parts[1])
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("at://%s/app.bsky.feed.post/%s", did, parts[3]), nil
}

func (c *Client) getPostRef(ctx context.Context, rawURI string) (strongRef, *strongRef, error) {
	atURI, err := c.NormalizePostURI(ctx, rawURI)
	if err != nil {
		return strongRef{}, nil, err
	}
	q := url.Values{"uris": {atURI}}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.feed.getPosts", q, nil, "", false)
	if err != nil {
		return strongRef{}, nil, oops.In(errDomain).Errorf("getPosts %q: %w", atURI, err)
	}
	var resp struct {
		Posts []struct {
			URI    string `json:"uri"`
			CID    string `json:"cid"`
			Record struct {
				Reply *struct {
					Root strongRef `json:"root"`
				} `json:"reply,omitempty"`
			} `json:"record"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return strongRef{}, nil, oops.In(errDomain).Errorf("decode getPosts: %w", err)
	}
	if len(resp.Posts) == 0 {
		return strongRef{}, nil, oops.In(errDomain).Errorf("post not found: %s", atURI)
	}
	p := resp.Posts[0]
	parent := strongRef{URI: p.URI, CID: p.CID}
	if p.Record.Reply != nil && p.Record.Reply.Root.URI != "" && p.Record.Reply.Root.CID != "" {
		root := p.Record.Reply.Root
		return parent, &root, nil
	}
	return parent, nil, nil
}

// CreatePost publishes a Bluesky post with facet detection and optional reply/quote/image embeds.
func (c *Client) CreatePost(ctx context.Context, in CreatePostInput) (*CreatePostOutput, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, oops.In(errDomain).New("post text is required")
	}
	if countGraphemes(in.Text) > maxPostLength {
		return nil, oops.In(errDomain).Errorf("post text exceeds %d character limit", maxPostLength)
	}
	if len(in.Images) > maxPostImages {
		return nil, oops.In(errDomain).Errorf("at most %d images are allowed per post", maxPostImages)
	}
	for _, img := range in.Images {
		if img.AspectRatio != nil && (img.AspectRatio.Width <= 0 || img.AspectRatio.Height <= 0) {
			return nil, oops.In(errDomain).New("image aspectRatio width and height must be positive")
		}
	}

	record := map[string]any{
		fieldType:   postCollection,
		"text":      in.Text,
		"createdAt": c.now().UTC().Format(time.RFC3339Nano),
	}
	if len(in.Langs) > 0 {
		record["langs"] = in.Langs
	}

	facets := c.detectFacets(ctx, in.Text)
	if len(facets) > 0 {
		record["facets"] = facets
	}

	if strings.TrimSpace(in.ReplyToURI) != "" {
		parent, root, err := c.getPostRef(ctx, in.ReplyToURI)
		if err != nil {
			return nil, oops.In(errDomain).Errorf("resolve reply target: %w", err)
		}
		if root == nil {
			root = &parent
		}
		record["reply"] = map[string]any{
			"root":   *root,
			"parent": parent,
		}
	}

	if strings.TrimSpace(in.QuoteURI) != "" || len(in.Images) > 0 {
		embed, err := c.buildEmbed(ctx, in.QuoteURI, in.Images)
		if err != nil {
			return nil, err
		}
		record["embed"] = embed
	}

	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(map[string]any{
		fieldRepo:       sess.did,
		fieldCollection: postCollection,
		fieldRecord:     record,
	})
	if err != nil {
		return nil, oops.In(errDomain).Errorf("marshal createRecord: %w", err)
	}

	body, sess, err := c.doAuthed(ctx, http.MethodPost, "com.atproto.repo.createRecord", nil, payload, "application/json", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("createRecord: %w", err)
	}

	var out struct {
		URI string `json:"uri"`
		CID string `json:"cid"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, oops.In(errDomain).Errorf("decode createRecord: %w", err)
	}

	return &CreatePostOutput{
		URI: out.URI,
		CID: out.CID,
		URL: postWebURL(sess.handle, out.URI),
	}, nil
}

func (c *Client) buildEmbed(ctx context.Context, quoteURI string, images []PostImage) (map[string]any, error) {
	hasQuote := strings.TrimSpace(quoteURI) != ""
	hasImages := len(images) > 0

	var quoteEmbed map[string]any
	if hasQuote {
		ref, _, err := c.getPostRef(ctx, quoteURI)
		if err != nil {
			return nil, oops.In(errDomain).Errorf("resolve quote target: %w", err)
		}
		quoteEmbed = map[string]any{
			fieldType:   "app.bsky.embed.record",
			fieldRecord: ref,
		}
	}

	var imagesEmbed map[string]any
	if hasImages {
		imagesEmbed = map[string]any{
			fieldType: "app.bsky.embed.images",
			"images":  images,
		}
	}

	if hasQuote && hasImages {
		return map[string]any{
			fieldType:   "app.bsky.embed.recordWithMedia",
			fieldRecord: quoteEmbed,
			"media":     imagesEmbed,
		}, nil
	}
	if hasQuote {
		return quoteEmbed, nil
	}
	return imagesEmbed, nil
}

func countGraphemes(s string) int {
	count := 0
	prevZWJ := false
	pendingRegional := false

	for _, r := range s {
		if r == '\u200d' { // Zero-Width Joiner binds next rune into current cluster
			prevZWJ = true
			pendingRegional = false
			continue
		}
		if prevZWJ {
			prevZWJ = false
			continue
		}
		if r == '\ufe0e' || r == '\ufe0f' || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) {
			continue
		}
		if (r >= 0x1F3FB && r <= 0x1F3FF) || (r >= 0xE0020 && r <= 0xE007F) { // Emoji skin-tone modifier or tag character
			continue
		}
		if r >= 0x1F1E6 && r <= 0x1F1FF { // Regional indicator pair (flags)
			if pendingRegional {
				pendingRegional = false
				continue
			}
			pendingRegional = true
			count++
			continue
		}
		pendingRegional = false
		count++
	}
	return count
}

func overlapsAny(start, end int, ranges [][2]int) bool {
	for _, r := range ranges {
		if start < r[1] && end > r[0] {
			return true
		}
	}
	return false
}

func (c *Client) detectFacets(ctx context.Context, text string) []map[string]any {
	var facets []map[string]any
	var linkRanges [][2]int

	for _, loc := range urlPattern.FindAllStringIndex(text, -1) {
		raw := text[loc[0]:loc[1]]
		trimmed := strings.TrimRight(raw, ".,;:!?)]}")
		if trimmed == "" {
			continue
		}
		end := loc[0] + len(trimmed)
		linkRanges = append(linkRanges, [2]int{loc[0], end})
		facets = append(facets, map[string]any{
			fieldIndex: map[string]int{fieldByteStart: loc[0], fieldByteEnd: end},
			fieldFeatures: []map[string]any{
				{fieldType: "app.bsky.richtext.facet#link", "uri": trimmed},
			},
		})
	}

	for _, match := range mentionPattern.FindAllStringSubmatchIndex(text, -1) {
		atIdx := match[2] - 1
		if overlapsAny(atIdx, match[3], linkRanges) {
			continue
		}
		handle := text[match[2]:match[3]]
		did, err := c.resolveHandle(ctx, handle)
		if err != nil {
			continue
		}
		facets = append(facets, map[string]any{
			fieldIndex: map[string]int{fieldByteStart: atIdx, fieldByteEnd: match[3]},
			fieldFeatures: []map[string]any{
				{fieldType: "app.bsky.richtext.facet#mention", "did": did},
			},
		})
	}

	for _, match := range tagPattern.FindAllStringSubmatchIndex(text, -1) {
		hashIdx := match[2] - 1
		if overlapsAny(hashIdx, match[3], linkRanges) {
			continue
		}
		tag := text[match[2]:match[3]]
		facets = append(facets, map[string]any{
			fieldIndex: map[string]int{fieldByteStart: hashIdx, fieldByteEnd: match[3]},
			fieldFeatures: []map[string]any{
				{fieldType: "app.bsky.richtext.facet#tag", "tag": tag},
			},
		})
	}

	return facets
}

func parseATURI(atURI string) (repo, collection, rkey string, err error) {
	if !strings.HasPrefix(atURI, "at://") {
		return "", "", "", oops.In(errDomain).Errorf("invalid at-uri %q", atURI)
	}
	trimmed := strings.TrimPrefix(atURI, "at://")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", oops.In(errDomain).Errorf("invalid at-uri %q", atURI)
	}
	return parts[0], parts[1], parts[2], nil
}

// DeletePost deletes a post belonging to the authenticated account.
func (c *Client) DeletePost(ctx context.Context, rawURI string) error {
	atURI, err := c.NormalizePostURI(ctx, rawURI)
	if err != nil {
		return err
	}
	repo, collection, rkey, err := parseATURI(atURI)
	if err != nil {
		return err
	}
	if collection != postCollection {
		return oops.In(errDomain).Errorf("cannot delete non-post collection %q", collection)
	}

	payload, err := json.Marshal(map[string]string{
		fieldRepo:       repo,
		fieldCollection: collection,
		"rkey":          rkey,
	})
	if err != nil {
		return oops.In(errDomain).Errorf("marshal deleteRecord: %w", err)
	}

	if _, _, err := c.doAuthed(ctx, http.MethodPost, "com.atproto.repo.deleteRecord", nil, payload, "application/json", false); err != nil {
		return oops.In(errDomain).Errorf("deleteRecord: %w", err)
	}
	return nil
}

type actorFollowProfile struct {
	DID    string `json:"did"`
	Viewer struct {
		Following string `json:"following"`
	} `json:"viewer"`
}

func (c *Client) resolveFollowProfile(ctx context.Context, actor string) (actorFollowProfile, error) {
	a := strings.TrimPrefix(strings.TrimSpace(actor), "@")
	if a == "" {
		return actorFollowProfile{}, oops.In(errDomain).New("actor is required")
	}
	raw, err := c.GetProfile(ctx, a)
	if err != nil {
		return actorFollowProfile{}, err
	}
	var profile actorFollowProfile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return actorFollowProfile{}, oops.In(errDomain).Errorf("decode getProfile: %w", err)
	}
	if profile.DID == "" {
		return actorFollowProfile{}, oops.In(errDomain).Errorf("getProfile %q: missing did", a)
	}
	return profile, nil
}

// Follow idempotently follows a Bluesky actor by handle or DID.
func (c *Client) Follow(ctx context.Context, actor string) (*FollowOutput, error) {
	profile, err := c.resolveFollowProfile(ctx, actor)
	if err != nil {
		return nil, err
	}
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	if profile.DID == sess.did {
		return nil, oops.In(errDomain).New("cannot follow self")
	}
	if followingURI := strings.TrimSpace(profile.Viewer.Following); followingURI != "" {
		return &FollowOutput{
			URI:              followingURI,
			SubjectDID:       profile.DID,
			AlreadyFollowing: true,
		}, nil
	}

	payload, err := json.Marshal(map[string]any{
		fieldRepo:       sess.did,
		fieldCollection: followCollection,
		fieldRecord: map[string]any{
			fieldType:   followCollection,
			"subject":   profile.DID,
			"createdAt": c.now().UTC().Format(time.RFC3339Nano),
		},
	})
	if err != nil {
		return nil, oops.In(errDomain).Errorf("marshal createRecord: %w", err)
	}

	body, _, err := c.doAuthed(ctx, http.MethodPost, "com.atproto.repo.createRecord", nil, payload, "application/json", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("createRecord: %w", err)
	}
	var out struct {
		URI string `json:"uri"`
		CID string `json:"cid"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, oops.In(errDomain).Errorf("decode createRecord: %w", err)
	}
	return &FollowOutput{
		URI:        out.URI,
		CID:        out.CID,
		SubjectDID: profile.DID,
	}, nil
}

// Unfollow idempotently unfollows a Bluesky actor by handle or DID.
func (c *Client) Unfollow(ctx context.Context, actor string) (*UnfollowOutput, error) {
	profile, err := c.resolveFollowProfile(ctx, actor)
	if err != nil {
		return nil, err
	}
	followingURI := strings.TrimSpace(profile.Viewer.Following)
	if followingURI == "" {
		return &UnfollowOutput{
			Unfollowed:   false,
			SubjectDID:   profile.DID,
			NotFollowing: true,
		}, nil
	}

	repo, collection, rkey, err := parseATURI(followingURI)
	if err != nil {
		return nil, err
	}
	if collection != followCollection {
		return nil, oops.In(errDomain).Errorf("cannot unfollow non-follow collection %q", collection)
	}

	payload, err := json.Marshal(map[string]string{
		fieldRepo:       repo,
		fieldCollection: collection,
		"rkey":          rkey,
	})
	if err != nil {
		return nil, oops.In(errDomain).Errorf("marshal deleteRecord: %w", err)
	}
	if _, _, err := c.doAuthed(ctx, http.MethodPost, "com.atproto.repo.deleteRecord", nil, payload, "application/json", false); err != nil {
		return nil, oops.In(errDomain).Errorf("deleteRecord: %w", err)
	}
	return &UnfollowOutput{
		Unfollowed: true,
		URI:        followingURI,
		SubjectDID: profile.DID,
	}, nil
}

// UploadBlob uploads raw bytes (max 1,000,000 bytes) to the account PDS.
func (c *Client) UploadBlob(ctx context.Context, data []byte, mimeType string) (*BlobRef, error) {
	if len(data) == 0 {
		return nil, oops.In(errDomain).New("blob data is required")
	}
	if len(data) > maxBlobBytes {
		return nil, oops.In(errDomain).Errorf("blob size %d exceeds %d byte limit", len(data), maxBlobBytes)
	}
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return nil, oops.In(errDomain).New("mime_type is required")
	}

	body, _, err := c.doAuthed(ctx, http.MethodPost, "com.atproto.repo.uploadBlob", nil, data, mt, false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("uploadBlob: %w", err)
	}

	var resp struct {
		Blob BlobRef `json:"blob"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, oops.In(errDomain).Errorf("decode uploadBlob: %w", err)
	}
	return &resp.Blob, nil
}

// GetProfile fetches a Bluesky actor profile, defaulting to the bound account handle.
func (c *Client) GetProfile(ctx context.Context, actor string) (json.RawMessage, error) {
	a := strings.TrimSpace(actor)
	if a == "" {
		a = c.handle
	}
	q := url.Values{"actor": {a}}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.actor.getProfile", q, nil, "", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("getProfile: %w", err)
	}
	return json.RawMessage(body), nil
}

// GetAuthorFeed fetches recent posts by an actor, defaulting to the bound account handle.
func (c *Client) GetAuthorFeed(ctx context.Context, actor string, limit int, cursor string) (json.RawMessage, error) {
	a := strings.TrimSpace(actor)
	if a == "" {
		a = c.handle
	}
	q := url.Values{"actor": {a}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.feed.getAuthorFeed", q, nil, "", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("getAuthorFeed: %w", err)
	}
	return json.RawMessage(body), nil
}

// GetPostThread fetches a post thread from an AT-URI or bsky.app post URL.
func (c *Client) GetPostThread(ctx context.Context, rawURI string, depth int) (json.RawMessage, error) {
	atURI, err := c.NormalizePostURI(ctx, rawURI)
	if err != nil {
		return nil, err
	}
	q := url.Values{"uri": {atURI}}
	if depth > 0 {
		q.Set("depth", strconv.Itoa(depth))
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.feed.getPostThread", q, nil, "", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("getPostThread: %w", err)
	}
	return json.RawMessage(body), nil
}

// SearchPosts searches Bluesky posts.
func (c *Client) SearchPosts(ctx context.Context, query string, limit int, sort, author string) (json.RawMessage, error) {
	if strings.TrimSpace(query) == "" {
		return nil, oops.In(errDomain).New("search query is required")
	}
	q := url.Values{"q": {query}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if sort != "" {
		q.Set("sort", sort)
	}
	if author != "" {
		q.Set("author", author)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.feed.searchPosts", q, nil, "", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("searchPosts: %w", err)
	}
	return json.RawMessage(body), nil
}

// ListNotifications fetches notifications for the authenticated account.
func (c *Client) ListNotifications(ctx context.Context, limit int, cursor string) (*NotificationsResponse, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "app.bsky.notification.listNotifications", q, nil, "", false)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("listNotifications: %w", err)
	}
	var resp NotificationsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, oops.In(errDomain).Errorf("decode listNotifications: %w", err)
	}
	return &resp, nil
}

// ListConvos lists Bluesky chat conversations via the chat service proxy.
func (c *Client) ListConvos(ctx context.Context, limit int, cursor string) (json.RawMessage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "chat.bsky.convo.listConvos", q, nil, "", true)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("listConvos: %w", err)
	}
	return json.RawMessage(body), nil
}

// GetMessages fetches messages in a Bluesky chat conversation.
func (c *Client) GetMessages(ctx context.Context, convoID string, limit int, cursor string) (json.RawMessage, error) {
	if strings.TrimSpace(convoID) == "" {
		return nil, oops.In(errDomain).New("convo_id is required")
	}
	q := url.Values{fieldConvoID: {convoID}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "chat.bsky.convo.getMessages", q, nil, "", true)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("getMessages: %w", err)
	}
	return json.RawMessage(body), nil
}

// SendMessage sends a Bluesky DM, resolving convo_id via getConvoForMembers if omitted.
func (c *Client) SendMessage(ctx context.Context, in SendMessageInput) (json.RawMessage, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, oops.In(errDomain).New("message text is required")
	}
	convoID := strings.TrimSpace(in.ConvoID)
	if convoID == "" {
		resolved, err := c.resolveConvoID(ctx, in.RecipientHandle, in.RecipientDID)
		if err != nil {
			return nil, err
		}
		convoID = resolved
	}

	payload, err := json.Marshal(map[string]any{
		fieldConvoID: convoID,
		"message":    map[string]string{"text": in.Text},
	})
	if err != nil {
		return nil, oops.In(errDomain).Errorf("marshal sendMessage: %w", err)
	}
	body, _, err := c.doAuthed(ctx, http.MethodPost, "chat.bsky.convo.sendMessage", nil, payload, "application/json", true)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("sendMessage: %w", err)
	}
	return json.RawMessage(body), nil
}

func (c *Client) resolveConvoID(ctx context.Context, recipientHandle, recipientDID string) (string, error) {
	did := strings.TrimSpace(recipientDID)
	if did == "" {
		if strings.TrimSpace(recipientHandle) == "" {
			return "", oops.In(errDomain).New("convo_id, recipient_handle, or recipient_did is required")
		}
		var err error
		did, err = c.resolveHandle(ctx, recipientHandle)
		if err != nil {
			return "", err
		}
	}
	q := url.Values{"members": {did}}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "chat.bsky.convo.getConvoForMembers", q, nil, "", true)
	if err != nil {
		return "", oops.In(errDomain).Errorf("getConvoForMembers: %w", err)
	}
	var resp struct {
		Convo struct {
			ID string `json:"id"`
		} `json:"convo"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", oops.In(errDomain).Errorf("decode getConvoForMembers: %w", err)
	}
	if resp.Convo.ID == "" {
		return "", oops.In(errDomain).New("getConvoForMembers returned empty convo id")
	}
	return resp.Convo.ID, nil
}

// AcceptConvo accepts a pending Bluesky chat conversation request.
func (c *Client) AcceptConvo(ctx context.Context, convoID string) (json.RawMessage, error) {
	if strings.TrimSpace(convoID) == "" {
		return nil, oops.In(errDomain).New("convo_id is required")
	}
	payload, err := json.Marshal(map[string]string{fieldConvoID: convoID})
	if err != nil {
		return nil, oops.In(errDomain).Errorf("marshal acceptConvo: %w", err)
	}
	body, _, err := c.doAuthed(ctx, http.MethodPost, "chat.bsky.convo.acceptConvo", nil, payload, "application/json", true)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("acceptConvo: %w", err)
	}
	return json.RawMessage(body), nil
}

// GetLog fetches the Bluesky chat event log starting after cursor.
func (c *Client) GetLog(ctx context.Context, cursor string) (*ConvoLogResponse, error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	body, _, err := c.doAuthed(ctx, http.MethodGet, "chat.bsky.convo.getLog", q, nil, "", true)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("getLog: %w", err)
	}
	var resp ConvoLogResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, oops.In(errDomain).Errorf("decode getLog: %w", err)
	}
	return &resp, nil
}

func postWebURL(handle, atURI string) string {
	parts := strings.Split(strings.TrimPrefix(atURI, "at://"), "/")
	if len(parts) == 3 && handle != "" {
		return fmt.Sprintf("https://bsky.app/profile/%s/post/%s", handle, parts[2])
	}
	return atURI
}
