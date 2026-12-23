package delivery

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestPNG(t *testing.T, dir, filename string) string {
	t.Helper()
	imgPath := filepath.Join(dir, filename)
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for x := range 10 {
		for y := range 10 {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	require.NoError(t, err, "failed to encode test png")
	err = os.WriteFile(imgPath, buf.Bytes(), 0o600)
	require.NoError(t, err, "failed to write test png")
	return imgPath
}

func TestExtractAndSanitizeMedia(t *testing.T) {
	tempDir := t.TempDir()
	img1 := createTestPNG(t, tempDir, "chart.png")
	img2 := createTestPNG(t, tempDir, "arch.png")

	input := "Here is the telemetry analysis:\n\n![Telemetry Chart](" + img1 + ")\n\nAnd the system architecture:\n![Architecture Diagram](" + img2 + ")\n\nAlso check this remote diagram:\n![Remote Architecture](https://example.com/remote.png)\n\n```markdown\n![Inside Code Block](not_an_image.png)\n```"

	cleanText, attachments := ExtractAndSanitizeMedia(input, tempDir)

	require.Len(t, attachments, 2, "Expected 2 attachments")

	assert.Equal(t, "chart.png", attachments[0].Filename, "Expected attachment 0 filename chart.png")
	assert.Equal(t, "arch.png", attachments[1].Filename, "Expected attachment 1 filename arch.png")
	assert.Equal(t, "image/png", attachments[0].ContentType, "Expected image/png MIME")

	// Verify clean text
	assert.NotContains(t, cleanText, img1, "Cleaned text should not contain raw local filepaths")
	assert.NotContains(t, cleanText, img2, "Cleaned text should not contain raw local filepaths")
	assert.Contains(t, cleanText, "**Telemetry Chart**", "Expected caption **Telemetry Chart** in clean text")
	assert.Contains(t, cleanText, "https://example.com/remote.png", "Remote URLs should be preserved in text")
	assert.Contains(t, cleanText, "![Inside Code Block](not_an_image.png)", "Code block content should be untouched")

	// Empty string
	text, atts := ExtractAndSanitizeMedia("", tempDir)
	assert.Equal(t, "", text, "expected empty text and nil atts for empty input")
	assert.Empty(t, atts, "expected empty text and nil atts for empty input")

	// Image without alt text
	imgNoAlt := createTestPNG(t, tempDir, "no_alt.png")
	textNoAlt, attsNoAlt := ExtractAndSanitizeMedia("Check this:\n![]("+imgNoAlt+")", tempDir)
	assert.Len(t, attsNoAlt, 1, "unexpected output for image without alt text")
	assert.NotContains(t, textNoAlt, "no_alt.png", "unexpected output for image without alt text")

	// Missing image without alt text
	textMissing, attsMissing := ExtractAndSanitizeMedia("Check this:\n![]("+filepath.Join(tempDir, "missing_no_alt.png")+")", tempDir)
	assert.Empty(t, attsMissing, "unexpected output for missing image without alt")
	assert.Contains(t, textMissing, "Image attachment unavailable: missing_no_alt.png", "unexpected output for missing image without alt")

	// Exceed MaxAttachmentsPerMessage (10 attachments limit)
	var sb strings.Builder
	for i := range 12 {
		imgPath := createTestPNG(t, tempDir, fmt.Sprintf("img_%d.png", i))
		sb.WriteString("![img](" + imgPath + ")\n")
	}
	_, attsMany := ExtractAndSanitizeMedia(sb.String(), tempDir)
	assert.Len(t, attsMany, MaxAttachmentsPerMessage, "expected max")
}

func TestCleanDuplicateBlankLines(t *testing.T) {
	t.Parallel()

	cleaned := cleanDuplicateBlankLines("line1\n\n\n\n\nline2")
	assert.Equal(t, "line1\n\nline2", cleaned, "expected collapsed blank lines")
}

func TestExtractMediaMissingFileGracefulDegradation(t *testing.T) {
	tempDir := t.TempDir()
	input := "Check this out:\n\n![Missing Chart](" + filepath.Join(tempDir, "missing.png") + ")\n\nDone."

	cleanText, attachments := ExtractAndSanitizeMedia(input, tempDir)

	require.Empty(t, attachments, "Expected 0 attachments for missing file")

	assert.Contains(t, cleanText, "*(Image attachment unavailable: Missing Chart - missing.png)*", "Expected fallback indicator for missing image")
}

func TestResolveAndValidateLocalImage_SecuritySandboxing(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Non-image file masquerading as png
	fakeImg := filepath.Join(tempDir, "fake.png")
	err := os.WriteFile(fakeImg, []byte("NOT_A_PNG_HEADER_DATA_SECRET_KEY=12345"), 0o600)
	require.NoError(t, err, "WriteFile")

	_, err = ResolveAndValidateLocalImage(fakeImg, tempDir)
	assert.Error(t, err, "Expected error for non-image file, got nil")

	// 2-3. Sandbox enforcement against a real, valid PNG outside the allowed
	// roots. Both fixtures live under t.TempDir() (portable across OSes), and
	// the roots are narrowed to allowedDir so deniedDir is outside the sandbox.
	// Safe to swap the package var: this test is not parallel, and parallel
	// tests only resume after sequential ones finish.
	allowedDir, deniedDir := t.TempDir(), t.TempDir()
	deniedPNG := createTestPNG(t, deniedDir, "denied.png")
	savedRoots := AllowedAttachmentRoots
	AllowedAttachmentRoots = []string{allowedDir}

	_, absErr := ResolveAndValidateLocalImage(deniedPNG, allowedDir)
	traversal, relErr := filepath.Rel(allowedDir, deniedPNG)
	var travErr error
	if relErr == nil {
		_, travErr = ResolveAndValidateLocalImage(traversal, allowedDir)
	}
	AllowedAttachmentRoots = savedRoots

	assert.ErrorContains(t, absErr, "access denied", "absolute path outside roots")
	require.NoError(t, relErr, "filepath.Rel")
	assert.ErrorContains(t, travErr, "access denied", "traversal %q", traversal)

	// 4. Zero byte file
	zeroFile := filepath.Join(tempDir, "zero.png")
	writeErr := os.WriteFile(zeroFile, []byte{}, 0o600)
	require.NoError(t, writeErr, "WriteFile")
	_, err = ResolveAndValidateLocalImage(zeroFile, tempDir)
	assert.Error(t, err, "Expected error for 0-byte file, got nil")

	// 5. Directory passed instead of regular file
	_, err = ResolveAndValidateLocalImage(tempDir, "")
	assert.Error(t, err, "Expected error when target is a directory, got nil")

	// 6. file:// URI prefix resolution
	validImg := createTestPNG(t, tempDir, "uri_test.png")
	att, err := ResolveAndValidateLocalImage("file://"+validImg, "")
	if assert.NoError(t, err, "resolve file:// URI") && assert.NotNil(t, att, "resolve file:// URI") {
		assert.Equal(t, "uri_test.png", att.Filename, "resolve file:// URI")
	}

	// 7. Relative path with baseDir
	attRel, err := ResolveAndValidateLocalImage("uri_test.png", tempDir)
	if assert.NoError(t, err, "resolve relative path with baseDir") && assert.NotNil(t, attRel, "resolve relative path with baseDir") {
		assert.Equal(t, "uri_test.png", attRel.Filename, "resolve relative path with baseDir")
	}
}

func TestToDiscordFile(t *testing.T) {
	att := &Attachment{
		Filename:    "chart.png",
		ContentType: "image/png",
		Data:        []byte("fake png bytes"),
	}
	df := att.ToDiscordFile()
	assert.Equal(t, "chart.png", df.Name)
	assert.Equal(t, "image/png", df.ContentType)
	assert.NotNil(t, df.Reader)
}

func TestSanitizeIntermediateStatus(t *testing.T) {
	single := "Everything is running smoothly! I'll keep working on this and check in shortly."
	assertSanitizedIntermediateStatusCases(t, []sanitizedIntermediateStatusCase{
		{
			name:  "repetitive intermediate status preambles stripped",
			input: "Everything is running smoothly! I'll keep working on this and check in shortly.\nEverything is running smoothly! I'll keep working on this and check in shortly.\nEverything is running smoothly! I'll keep working on this and check in shortly.\nThe review panel ran a full 4-expert architectural audit.",
			want:  "The review panel ran a full 4-expert architectural audit.",
		},
		{
			name:  "single intermediate status with no other content preserved",
			input: single,
			want:  single,
		},
		{
			name:  "consecutive identical lines deduplicated",
			input: "Header line\nSame detail line\nSame detail line\nFooter line",
			want:  "Header line\nSame detail line\nFooter line",
		},
		{
			name:  "whitespace-only input sanitizes to empty",
			input: "   ",
			want:  "",
		},
	})
}

type sanitizedIntermediateStatusCase struct {
	name  string
	input string
	want  string
}

func assertSanitizedIntermediateStatusCases(t *testing.T, cases []sanitizedIntermediateStatusCase) {
	t.Helper()
	for _, tc := range cases {
		got := SanitizeIntermediateStatus(tc.input)
		assert.Equal(t, tc.want, got, "[%s] SanitizeIntermediateStatus() = %q, want %q", tc.name, got, tc.want)
	}
}

func TestSanitizeIntermediateStatus_ComplexCodeFences(t *testing.T) {
	assertSanitizedIntermediateStatusCases(t, []sanitizedIntermediateStatusCase{
		{
			name:  "repeated braces inside code fences preserved",
			input: "Here is some code:\n```go\nfunc test() {\n\tif true {\n\t}\n\tif false {\n\t}\n}\n```\nOutside line\nOutside line\nFinal line",
			want:  "Here is some code:\n```go\nfunc test() {\n\tif true {\n\t}\n\tif false {\n\t}\n}\n```\nOutside line\nFinal line",
		},
		{
			name:  "single-line code span outside deduplication",
			input: "Intro\n```bash echo \"hello\"```\nDuplicate outside\nDuplicate outside\nDone",
			want:  "Intro\n```bash echo \"hello\"```\nDuplicate outside\nDone",
		},
		{
			name:  "tilde block content preserved",
			input: "Tilde test:\n~~~python\ndef foo():\n    return 1\n    return 1\n~~~\nDuplicate outside\nDuplicate outside",
			want:  "Tilde test:\n~~~python\ndef foo():\n    return 1\n    return 1\n~~~\nDuplicate outside",
		},
		{
			name:  "blockquoted fence handled",
			input: "> ```json\n> {\n> }\n> }\n> ```\nOut\nOut",
			want:  "> ```json\n> {\n> }\n> }\n> ```\nOut",
		},
	})
}

func TestResolveAndValidateLocalImage_MIMETypesAndEdges(t *testing.T) {
	tmpDir := t.TempDir()

	// Empty file
	emptyFile := filepath.Join(tmpDir, "empty.png")
	err := os.WriteFile(emptyFile, []byte(""), 0o644)
	require.NoError(t, err, "WriteFile")
	_, err = ResolveAndValidateLocalImage(emptyFile, tmpDir)
	assert.Error(t, err, "expected error for empty file")

	// Non-regular file (directory)
	subDir := filepath.Join(tmpDir, "dir.png")
	err = os.MkdirAll(subDir, 0o755)
	require.NoError(t, err, "MkdirAll")
	_, err = ResolveAndValidateLocalImage(subDir, tmpDir)
	assert.Error(t, err, "expected error for directory")

	// Octet stream extensions (.png, .jpg, .gif, .webp, audio and video files)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".wav", ".mp3", ".ogg", ".m4a", ".flac", ".mp4", ".webm", ".mov"} {
		f := filepath.Join(tmpDir, "sample"+ext)
		writeErr := os.WriteFile(f, []byte{0x00, 0x01, 0x02, 0x03, 0x04}, 0o644)
		require.NoError(t, writeErr, "WriteFile")
		att, resolveErr := ResolveAndValidateLocalImage(f, tmpDir)
		assert.NoError(t, resolveErr, "unexpected error for %s", ext)
		if assert.NotNil(t, att, "attachment for %s", ext) {
			assert.True(t, strings.HasPrefix(att.ContentType, "image/") || strings.HasPrefix(att.ContentType, "audio/") || strings.HasPrefix(att.ContentType, "video/"),
				"expected image/, audio/, or video/ contentType for %s, got %+v", ext, att)
		}
	}

	// Octet stream unsupported extension (.bin)
	unsupportedFile := filepath.Join(tmpDir, "sample.bin")
	err = os.WriteFile(unsupportedFile, []byte{0x00, 0x01, 0x02, 0x03, 0x04}, 0o644)
	require.NoError(t, err, "WriteFile")
	_, err = ResolveAndValidateLocalImage(unsupportedFile, tmpDir)
	assert.Error(t, err, "expected error for unsupported bin MIME type")

	// File above legacy 8 MiB cap but within 20 MiB Discord cap succeeds
	midFile := filepath.Join(tmpDir, "mid.png")
	mf, err := os.Create(midFile)
	require.NoError(t, err, "os.Create")
	err = mf.Truncate(9 * 1024 * 1024)
	require.NoError(t, err, "Truncate")
	err = mf.Close()
	require.NoError(t, err, "Close")
	midAtt, err := ResolveAndValidateLocalImage(midFile, tmpDir)
	require.NoError(t, err, "expected 9 MiB file to succeed within 20 MiB cap")
	assert.Len(t, midAtt.Data, 9*1024*1024)

	// Oversized file > MaxAttachmentSizeBytes
	bigFile := filepath.Join(tmpDir, "big.png")
	bf, err := os.Create(bigFile)
	require.NoError(t, err, "os.Create")
	err = bf.Truncate(21 * 1024 * 1024)
	require.NoError(t, err, "Truncate")
	err = bf.Close()
	require.NoError(t, err, "Close")
	_, err = ResolveAndValidateLocalImage(bigFile, tmpDir)
	assert.Error(t, err, "expected error for file exceeding max attachment size")

	// Relative path without baseDir
	_, err = ResolveAndValidateLocalImage("relative/path.png", "")
	assert.Error(t, err, "expected error for relative path without baseDir")
}

func TestResolveAndValidateLocalImage_AudioAndHeaderSniffing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		filename   string
		headerData []byte
		wantMIME   string
		wantErr    bool
	}{
		{
			name:       "valid ogg with OggS header",
			filename:   "audio.ogg",
			headerData: []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00"),
			wantMIME:   "audio/ogg",
			wantErr:    false,
		},
		{
			name:       "valid m4a with ftyp box",
			filename:   "audio.m4a",
			headerData: []byte("\x00\x00\x00\x1cftypM4A \x00\x00\x02\x00isomiso2mp41"),
			wantMIME:   "audio/mp4",
			wantErr:    false,
		},
		{
			name:       "valid wav with RIFF WAVE header",
			filename:   "audio.wav",
			headerData: []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x02\x00"),
			wantMIME:   "audio/wav",
			wantErr:    false,
		},
		{
			name:       "valid flac with fLaC header",
			filename:   "audio.flac",
			headerData: []byte("fLaC\x00\x00\x00\x22\x10\x00\x10\x00"),
			wantMIME:   "audio/flac",
			wantErr:    false,
		},
		{
			name:       "valid mp3 with ID3 header",
			filename:   "audio.mp3",
			headerData: []byte("ID3\x03\x00\x00\x00\x00\x00\x20"),
			wantMIME:   "audio/mpeg",
			wantErr:    false,
		},
		{
			name:       "valid mp4 with ftyp box",
			filename:   "video.mp4",
			headerData: []byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41"),
			wantMIME:   "video/mp4",
			wantErr:    false,
		},
		{
			name:       "valid webm with EBML header",
			filename:   "video.webm",
			headerData: []byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01"),
			wantMIME:   "video/webm",
			wantErr:    false,
		},
		{
			name:       "valid mov with ftyp qt box",
			filename:   "video.mov",
			headerData: []byte("\x00\x00\x00\x14ftypqt  \x20\x05\x03\x00qt  "),
			wantMIME:   "video/quicktime",
			wantErr:    false,
		},
		{
			name:       "plaintext masquerading as ogg rejected",
			filename:   "fake.ogg",
			headerData: []byte("Hello, this is just plain text content masquerading as ogg audio file."),
			wantMIME:   "",
			wantErr:    true,
		},
		{
			name:       "plaintext masquerading as m4a rejected",
			filename:   "fake.m4a",
			headerData: []byte("This is plain text not m4a."),
			wantMIME:   "",
			wantErr:    true,
		},
		{
			name:       "plaintext masquerading as mp4 rejected",
			filename:   "fake.mp4",
			headerData: []byte("This is plain text masquerading as an mp4 video."),
			wantMIME:   "",
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			filePath := filepath.Join(tmpDir, tc.filename)
			err := os.WriteFile(filePath, tc.headerData, 0o600)
			require.NoError(t, err, "failed to write test file")

			att, err := ResolveAndValidateLocalImage(filePath, tmpDir)
			if tc.wantErr {
				require.Error(t, err, "expected error, got nil")
				return
			}
			require.NoError(t, err, "unexpected")
			assert.Equal(t, tc.wantMIME, att.ContentType, "got ContentType")
		})
	}
}

func TestExtractAndSanitizeMedia_EdgePaths(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Dot path: ![Alt](.)
	out, media := ExtractAndSanitizeMedia("Here is: ![My Dot](.)", tmpDir)
	require.Empty(t, media, "expected 0 attachments for dot path")
	assert.Contains(t, out, "*(Image attachment unavailable: My Dot - image)*", "expected fallback with 'image' basename")

	// 2. Missing image without alt text: ![](/does/not/exist.png)
	out2, media2 := ExtractAndSanitizeMedia("Here is: ![](/does/not/exist.png)", tmpDir)
	require.Empty(t, media2, "expected 0 attachments for missing image")
	assert.Contains(t, out2, "*(Image attachment unavailable: exist.png)*", "expected fallback without alt text")
}

type extractSanitizeMediaTestCase struct {
	name               string
	input              string
	wantAttachments    int
	wantAttachmentName string
	wantContentType    string
	wantTextContain    string
	wantTextNotContain string
}

func runExtractSanitizeMediaCase(t *testing.T, tc extractSanitizeMediaTestCase) {
	t.Helper()
	cleanText, attachments := ExtractAndSanitizeMedia(tc.input, "")
	require.Len(t, attachments, tc.wantAttachments, "expected")
	if tc.wantAttachments > 0 {
		assert.Equal(t, tc.wantAttachmentName, attachments[0].Filename, "expected attachment name")
		assert.Equal(t, tc.wantContentType, attachments[0].ContentType, "expected content type")
	}
	if tc.wantTextContain != "" {
		assert.Contains(t, cleanText, tc.wantTextContain, "cleanText")
	}
	if tc.wantTextNotContain != "" {
		assert.NotContains(t, cleanText, tc.wantTextNotContain, "cleanText")
	}
}

func TestExtractAndSanitizeMedia_InternalAerialImages(t *testing.T) {
	// Generate valid test PNG data
	img := image.NewRGBA(image.Rect(0, 0, 5, 5))
	var pngBuf bytes.Buffer
	err := png.Encode(&pngBuf, img)
	require.NoError(t, err, "failed to encode png")
	validPNGData := pngBuf.Bytes()

	// Setup mock internal server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media/storyboard.png":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validPNGData)
		case "/media/noext":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validPNGData)
		case "/media/notfound.png":
			http.NotFound(w, r)
		case "/media/error.png":
			w.WriteHeader(http.StatusInternalServerError)
		case "/media/empty.png":
			w.WriteHeader(http.StatusOK)
		case "/media/oversized.png":
			w.WriteHeader(http.StatusOK)
			chunk := make([]byte, 1024*1024)
			for range 21 {
				_, _ = w.Write(chunk)
			}
		case "/media/corrupt.png":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("not a valid image or audio format"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err, "failed to parse server url")

	// Register test server host in AllowedInternalHosts
	serverHost := strings.ToLower(serverURL.Hostname())
	AllowedInternalHosts[serverHost] = true
	defer delete(AllowedInternalHosts, serverHost)

	tests := []extractSanitizeMediaTestCase{
		{
			name:               "valid internal image attached and replaced with alt text",
			input:              fmt.Sprintf("Episode ready:\n![Garage Storyboard](%s/media/storyboard.png)", server.URL),
			wantAttachments:    1,
			wantAttachmentName: "storyboard.png",
			wantContentType:    "image/png",
			wantTextContain:    "**Garage Storyboard**",
			wantTextNotContain: server.URL,
		},
		{
			name:               "valid internal image without extension defaults to image.jpg",
			input:              fmt.Sprintf("Episode ready:\n![Snapshot](%s/media/noext)", server.URL),
			wantAttachments:    1,
			wantAttachmentName: "image.jpg",
			wantContentType:    "image/png",
			wantTextContain:    "**Snapshot**",
			wantTextNotContain: server.URL,
		},
		{
			name:               "404 internal image fallback indicator",
			input:              fmt.Sprintf("Check this:\n![Missing](%s/media/notfound.png)", server.URL),
			wantAttachments:    0,
			wantTextContain:    "*(Image attachment unavailable: Missing - notfound.png)*",
			wantTextNotContain: server.URL,
		},
		{
			name:               "500 internal image fallback indicator",
			input:              fmt.Sprintf("Check this:\n![Broken](%s/media/error.png)", server.URL),
			wantAttachments:    0,
			wantTextContain:    "*(Image attachment unavailable: Broken - error.png)*",
			wantTextNotContain: server.URL,
		},
		{
			name:               "empty internal image fallback indicator",
			input:              fmt.Sprintf("Check this:\n![Empty](%s/media/empty.png)", server.URL),
			wantAttachments:    0,
			wantTextContain:    "*(Image attachment unavailable: Empty - empty.png)*",
			wantTextNotContain: server.URL,
		},
		{
			name:               "oversized internal image fallback indicator",
			input:              fmt.Sprintf("Check this:\n![Big](%s/media/oversized.png)", server.URL),
			wantAttachments:    0,
			wantTextContain:    "*(Image attachment unavailable: Big - oversized.png)*",
			wantTextNotContain: server.URL,
		},
		{
			name:               "corrupt non-image internal payload fallback indicator",
			input:              fmt.Sprintf("Check this:\n![Corrupt](%s/media/corrupt.png)", server.URL),
			wantAttachments:    0,
			wantTextContain:    "*(Image attachment unavailable: Corrupt - corrupt.png)*",
			wantTextNotContain: server.URL,
		},
		{
			name:               "external public url is untouched for discord unfurling",
			input:              "Here is an external diagram:\n![External Diagram](https://example.com/remote.png)",
			wantAttachments:    0,
			wantTextContain:    "![External Diagram](https://example.com/remote.png)",
			wantTextNotContain: "**External Diagram**",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runExtractSanitizeMediaCase(t, tc)
		})
	}
}

type resolveFetchInternalImageCase struct {
	name            string
	rawURL          string
	filename        string
	wantErr         bool
	wantErrSentinel error
	// wantNotSentinel requires the error not to wrap ErrInvalidInternalAttachment (retryable).
	wantNotSentinel bool
	wantFilename    string
	wantContentType string
}

func runResolveFetchInternalImageCase(t *testing.T, tc resolveFetchInternalImageCase) {
	t.Helper()
	att, err := ResolveAndFetchInternalAttachment(t.Context(), tc.rawURL, tc.filename)
	if tc.wantErr {
		require.Error(t, err, "expected error for %s, got nil", tc.rawURL)
		if tc.wantErrSentinel != nil {
			assert.ErrorIs(t, err, tc.wantErrSentinel)
		}
		if tc.wantNotSentinel {
			assert.NotErrorIs(t, err, ErrInvalidInternalAttachment, "expected retryable error")
		}
		return
	}
	require.NoError(t, err, "unexpected error for %s", tc.rawURL)
	assert.Equal(t, tc.wantFilename, att.Filename, "expected filename")
	assert.Equal(t, tc.wantContentType, att.ContentType, "expected content type")
}

func TestResolveAndFetchInternalImage_Validation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 5, 5))
	var pngBuf bytes.Buffer
	err := png.Encode(&pngBuf, img)
	require.NoError(t, err, "failed to encode png")
	validPNGData := pngBuf.Bytes()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media/pic.png":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validPNGData)
		case "/media/data.json":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/media/redirect-disallowed":
			http.Redirect(w, r, "http://external.example.com/pic.png", http.StatusFound)
		case "/media/redirect-allowed":
			http.Redirect(w, r, "/media/pic.png", http.StatusFound)
		case "/media/unavailable.png":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/media/timeout.png":
			w.WriteHeader(http.StatusRequestTimeout)
		case "/media/throttled.png":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/media/forbidden.png":
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err, "failed to parse server url")
	serverHost := strings.ToLower(serverURL.Hostname())
	AllowedInternalHosts[serverHost] = true
	defer delete(AllowedInternalHosts, serverHost)

	origTransport := internalMediaHTTPClient.Transport
	internalMediaHTTPClient.Transport = &mockRoundTripper{roundTrip: func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "vision.aerial" {
			return nil, errors.New("dial tcp: connection refused")
		}
		return http.DefaultTransport.RoundTrip(req)
	}}
	defer func() { internalMediaHTTPClient.Transport = origTransport }()

	tests := []resolveFetchInternalImageCase{
		{
			name:            "disallowed non-internal domain",
			rawURL:          "https://example.com/pic.png",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{
			name:            "invalid url format",
			rawURL:          "://invalid-url",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{
			name:            "unsupported scheme file",
			rawURL:          "file:///vision.aerial/media/test.png",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{
			name:            "internal .aerial host with connection refused stays retryable",
			rawURL:          "http://vision.aerial:59999/nonexistent.jpg",
			wantErr:         true,
			wantNotSentinel: true,
		},
		{
			name:            "valid image with inferred filename",
			rawURL:          server.URL + "/media/pic.png",
			filename:        "",
			wantErr:         false,
			wantFilename:    "pic.png",
			wantContentType: "image/png",
		},
		{
			name:            "valid image with custom filename",
			rawURL:          server.URL + "/media/pic.png",
			filename:        "custom.png",
			wantErr:         false,
			wantFilename:    "custom.png",
			wantContentType: "image/png",
		},
		{
			name:            "valid json payload",
			rawURL:          server.URL + "/media/data.json",
			filename:        "data.json",
			wantErr:         false,
			wantFilename:    "data.json",
			wantContentType: "application/json",
		},
		{
			name:            "invalid traversal filename",
			rawURL:          server.URL + "/media/pic.png",
			filename:        "../evil.png",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{
			name:            "invalid newline in filename",
			rawURL:          server.URL + "/media/pic.png",
			filename:        "line\nbreak.png",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{
			name:            "disallowed redirect target",
			rawURL:          server.URL + "/media/redirect-disallowed",
			filename:        "redirect.png",
			wantErr:         true,
			wantErrSentinel: ErrInvalidInternalAttachment,
		},
		{name: "upstream 404 is an invalid attachment", rawURL: server.URL + "/media/missing.png", wantErr: true, wantErrSentinel: ErrInvalidInternalAttachment},
		{name: "upstream 503 stays retryable", rawURL: server.URL + "/media/unavailable.png", wantErr: true, wantNotSentinel: true},
		{name: "upstream 408 stays retryable", rawURL: server.URL + "/media/timeout.png", wantErr: true, wantNotSentinel: true},
		{name: "upstream 429 stays retryable", rawURL: server.URL + "/media/throttled.png", wantErr: true, wantNotSentinel: true},
		{name: "upstream 403 is an invalid attachment", rawURL: server.URL + "/media/forbidden.png", wantErr: true, wantErrSentinel: ErrInvalidInternalAttachment},
		{
			name:            "allowed redirect target",
			rawURL:          server.URL + "/media/redirect-allowed",
			filename:        "redirect.png",
			wantErr:         false,
			wantFilename:    "redirect.png",
			wantContentType: "image/png",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runResolveFetchInternalImageCase(t, tc)
		})
	}

	imgAtt, err := ResolveAndFetchInternalImage(server.URL + "/media/pic.png")
	if assert.NoError(t, err, "ResolveAndFetchInternalImage failed on valid image") {
		assert.Equal(t, "pic.png", imgAtt.Filename, "ResolveAndFetchInternalImage")
	}
	_, err = ResolveAndFetchInternalImage(server.URL + "/media/data.json")
	assert.Error(t, err, "expected ResolveAndFetchInternalImage to reject JSON payload")
}

func TestSanitizeIntermediateStatus_HarnessChatter(t *testing.T) {
	assertSanitizedIntermediateStatusCases(t, []sanitizedIntermediateStatusCase{
		{
			name:  "harness chatter stripped",
			input: "Waiting for unit test suite completion on PR #225.\nWaiting on Docker image builds for dashboard on PR #225.\nHandled, boss—PR #225 is merged and synced! 🍵",
			want:  "Handled, boss—PR #225 is merged and synced! 🍵",
		},
		{
			name:  "conversational sentences preserved",
			input: "Waiting on your decision between Option A and Option B.\nPlease let me know.",
			want:  "Waiting on your decision between Option A and Option B.\nPlease let me know.",
		},
		{
			name:  "lines inside code block preserved",
			input: "Here is a script:\n```bash\nwaiting for unit test suite completion\n```\nDone.",
			want:  "Here is a script:\n```bash\nwaiting for unit test suite completion\n```\nDone.",
		},
		{
			name:  "indented list following chatter dedented uniformly",
			input: "Everything is running smoothly! I'll keep working on this and check in shortly.\nWaiting for unit test suite completion.\n  - **coven**: cpu = 100\n  - **hangar**: cpu = 100",
			want:  "- **coven**: cpu = 100\n- **hangar**: cpu = 100",
		},
	})
}

func TestInternalFetchStatusError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		status       int
		wantErr      bool
		wantTerminal bool
	}{
		{name: "200 ok", status: 200},
		{name: "204 retryable", status: 204, wantErr: true},
		{name: "302 retryable", status: 302, wantErr: true},
		{name: "400 terminal", status: 400, wantErr: true, wantTerminal: true},
		{name: "404 terminal", status: 404, wantErr: true, wantTerminal: true},
		{name: "408 retryable", status: 408, wantErr: true},
		{name: "410 terminal", status: 410, wantErr: true, wantTerminal: true},
		{name: "429 retryable", status: 429, wantErr: true},
		{name: "499 terminal", status: 499, wantErr: true, wantTerminal: true},
		{name: "500 retryable", status: 500, wantErr: true},
		{name: "502 retryable", status: 502, wantErr: true},
		{name: "504 retryable", status: 504, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := internalFetchStatusError(tc.status)
			if tc.wantErr {
				require.Error(t, err, "internalFetchStatusError(%d)", tc.status)
			} else {
				require.NoError(t, err, "internalFetchStatusError(%d)", tc.status)
			}
			got := errors.Is(err, ErrInvalidInternalAttachment)
			assert.Equal(t, tc.wantTerminal, got, "internalFetchStatusError(%d) terminal = %v, want %v", tc.status, got, tc.wantTerminal)
		})
	}
}

func TestExtractAndSanitizeMedia_RelativeRefs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		ref         string
		wantFiles   []string
		wantSnippet string
	}{
		{name: "relative ref resolves in session dir", ref: "chart.png", wantFiles: []string{"chart.png"}, wantSnippet: "**Chart**"},
		{name: "missing relative ref falls back", ref: "absent.png", wantFiles: nil, wantSnippet: "*(Image attachment unavailable: Chart - absent.png)*"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sessionDir := filepath.Join(t.TempDir(), "brain", "sess-1")
			require.NoError(t, os.MkdirAll(sessionDir, 0o755), "MkdirAll")
			createTestPNG(t, sessionDir, "chart.png")

			text, atts := ExtractAndSanitizeMedia("See ![Chart]("+tc.ref+")", sessionDir)

			var gotFiles []string
			for _, a := range atts {
				gotFiles = append(gotFiles, a.Filename)
			}
			assert.Equal(t, tc.wantFiles, gotFiles, "attachment filenames")
			assert.Equal(t, "See "+tc.wantSnippet, text, "sanitized text")
		})
	}
}

// TestExtractAndSanitizeMedia_EmptyBaseDirIgnoresWorkingDir proves relative refs
// never resolve against the process working directory. chart.png in the cwd is a
// symlink to a valid PNG under an allowed root, so a cwd fallback would attach it.
// Not parallel: t.Chdir changes process-wide state.
func TestExtractAndSanitizeMedia_EmptyBaseDirIgnoresWorkingDir(t *testing.T) {
	target := createTestPNG(t, t.TempDir(), "real.png")
	cwd := t.TempDir()
	require.NoError(t, os.Symlink(target, filepath.Join(cwd, "chart.png")), "Symlink")
	t.Chdir(cwd)

	text, atts := ExtractAndSanitizeMedia("See ![Chart](chart.png)", "")

	assert.Empty(t, atts, "attachments")
	assert.Equal(t, "See *(Image attachment unavailable: Chart - chart.png)*", text, "sanitized text")
}
