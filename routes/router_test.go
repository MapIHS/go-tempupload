package routes

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-chi/chi/v5/middleware"
)

const (
	testKey      = "0123456789abcdef0123456789abcdef"
	otherKey     = "fedcba9876543210fedcba9876543210"
	originSecret = "origin-secret-origin-secret-origin"
)

func testUpload() *Upload {
	client := s3.New(s3.Options{
		Region:       "auto",
		BaseEndpoint: aws.String("https://storage.example"),
		Credentials:  credentials.NewStaticCredentialsProvider("id", "secret", ""),
	})
	return NewUploadRoute(&Upload{
		Bucket:    "bucket",
		Presigner: s3.NewPresignClient(client),
		Expires:   15 * time.Minute,
		MaxUpload: 32 << 20,
		KeyPrefix: "uploads/",
	})
}

func testRouter() http.Handler {
	return NewRouter(Options{Upload: testUpload(), APIKeys: []string{testKey, otherKey}})
}

type presigned struct {
	Key       string      `json:"key"`
	UploadURL string      `json:"upload_url"`
	Method    string      `json:"method"`
	Headers   http.Header `json:"headers"`
}

func requestPresign(h http.Handler, key, filename, contentType string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"filename": filename, "content_type": contentType, "size": 5})
	req := httptest.NewRequest(http.MethodPost, "/upload/presign", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustPresign(t *testing.T, filename, contentType string) presigned {
	t.Helper()
	rec := requestPresign(testRouter(), testKey, filename, contentType)
	if rec.Code != http.StatusOK {
		t.Fatalf("presign %q: status %d: %s", filename, rec.Code, rec.Body)
	}
	var out struct {
		Data presigned `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Data
}

// signedHeaders returns the headers storage refuses to do without.
func signedHeaders(t *testing.T, rawURL string) []string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(u.Query().Get("X-Amz-SignedHeaders"), ";")
}

func TestPresignRequiresAPIKey(t *testing.T) {
	h := testRouter()
	for name, tc := range map[string]struct {
		key  string
		want int
	}{
		"missing":              {"", http.StatusUnauthorized},
		"wrong":                {strings.Repeat("x", 32), http.StatusUnauthorized},
		"prefix of a real key": {testKey[:31], http.StatusUnauthorized},
		"both keys in one":     {testKey + "," + otherKey, http.StatusUnauthorized},
		"first key":            {testKey, http.StatusOK},
		"second key":           {otherKey, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			rec := requestPresign(h, tc.key, "a.png", "image/png")
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d", rec.Code, tc.want)
			}
			if tc.want != http.StatusOK && strings.Contains(rec.Body.String(), "X-Amz-") {
				t.Fatal("rejected request still received a signed URL")
			}
		})
	}
}

func TestPresignIsClosedWithoutConfiguredKeys(t *testing.T) {
	h := NewRouter(Options{Upload: testUpload()})
	for _, key := range []string{"", testKey} {
		if rec := requestPresign(h, key, "a.png", "image/png"); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("key %q: status %d, want 503", key, rec.Code)
		}
	}
}

func TestDownloadsStayPublic(t *testing.T) {
	rec := httptest.NewRecorder()
	testRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/file/uploads/abc.png", nil))
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "/uploads/abc.png?") {
		t.Fatalf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	testRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/file/private/abc.png", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("key outside the prefix: status %d", rec.Code)
	}
}

func TestOnlyMediaIsShownInline(t *testing.T) {
	for contentType, inline := range map[string]bool{
		"image/jpeg":                    true,
		"image/webp":                    true,
		"video/mp4":                     true,
		"audio/mpeg":                    true,
		"application/ogg":               true, // what Go detects for WhatsApp voice notes
		"IMAGE/PNG":                     true,
		"text/html":                     false,
		"text/html; charset=utf-8":      false,
		"application/xhtml+xml":         false,
		"image/svg+xml":                 false,
		"Image/SVG+XML; charset=utf-8":  false,
		"text/xml":                      false,
		"application/pdf":               false,
		"application/octet-stream":      false,
		"multipart/x-mixed-replace;a=b": false,
		"":                              false,
	} {
		t.Run(contentType, func(t *testing.T) {
			got := mustPresign(t, "a.bin", contentType)
			disposition := got.Headers.Get("Content-Disposition")
			if inline {
				if disposition != "" {
					t.Fatalf("media forced to download: %q", disposition)
				}
				return
			}
			if disposition != "attachment" {
				t.Fatalf("Content-Disposition = %q, want attachment", disposition)
			}
			// Unsigned, the uploader could simply leave the header out.
			if !slices.Contains(signedHeaders(t, got.UploadURL), "content-disposition") {
				t.Fatalf("Content-Disposition is not signed: %v", signedHeaders(t, got.UploadURL))
			}
		})
	}
}

func TestPresignedURLCannotReplaceAStoredFile(t *testing.T) {
	got := mustPresign(t, "a.png", "image/png")
	if v := got.Headers.Get("If-None-Match"); v != "*" {
		t.Fatalf("If-None-Match = %q, want *", v)
	}
	if !slices.Contains(signedHeaders(t, got.UploadURL), "if-none-match") {
		t.Fatalf("If-None-Match is not signed: %v", signedHeaders(t, got.UploadURL))
	}
}

func TestPresignStillPinsSizeAndType(t *testing.T) {
	got := mustPresign(t, "a.png", "image/png")
	signed := signedHeaders(t, got.UploadURL)
	for _, h := range []string{"content-length", "content-type", "host"} {
		if !slices.Contains(signed, h) {
			t.Errorf("%s is not signed: %v", h, signed)
		}
	}
	if got.Method != http.MethodPut || got.Headers.Get("Content-Length") != "5" || got.Headers.Get("Content-Type") != "image/png" {
		t.Fatalf("unexpected response: %+v", got)
	}
}

func TestKeyExtensionIsSafeInALink(t *testing.T) {
	for filename, want := range map[string]string{
		"photo.PNG":                    ".png",
		"foto.jfif":                    ".jfif",
		"backup.tar.gz":                ".gz",
		"arsip.7z":                     ".7z",
		"tanpa-ekstensi":               ".bin",
		"titik.":                       ".bin",
		"skripsi v1.2 final (revisi)":  ".bin",
		"laporan.pdf #1":               ".bin",
		"a.html?x=1":                   ".bin",
		"foto.jp g":                    ".bin",
		"y.<svg onload=1>":             ".bin",
		"dokumen.é":                    ".bin",
		"x." + strings.Repeat("a", 60): ".bin",
	} {
		t.Run(filename, func(t *testing.T) {
			key := mustPresign(t, filename, "image/png").Key
			if !regexp.MustCompile(`^uploads/[0-9a-f]{32}` + regexp.QuoteMeta(want) + `$`).MatchString(key) {
				t.Fatalf("key %q, want extension %q", key, want)
			}
		})
	}
}

func TestOriginSecretGuardsEverythingButHealth(t *testing.T) {
	locked := NewRouter(Options{Upload: testUpload(), APIKeys: []string{testKey}, OriginSecrets: []string{originSecret}})
	get := func(h http.Handler, path, secret string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if secret != "" {
			req.Header.Set("X-Origin-Secret", secret)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, tc := range []struct {
		name, path, secret string
		want               int
	}{
		{"direct download", "/file/uploads/a.png", "", http.StatusForbidden},
		{"wrong secret", "/file/uploads/a.png", strings.Repeat("x", 34), http.StatusForbidden},
		{"unknown path", "/wp-login.php", "", http.StatusForbidden},
		{"through our zone", "/file/uploads/a.png", originSecret, http.StatusFound},
		{"health", "/health", "", http.StatusOK},
	} {
		if got := get(locked, tc.path, tc.secret); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
	if rec := requestPresign(locked, testKey, "a.png", "image/png"); rec.Code != http.StatusForbidden {
		t.Errorf("direct presign with a valid key: status %d, want 403", rec.Code)
	}
	if got := get(testRouter(), "/file/uploads/a.png", ""); got != http.StatusFound {
		t.Errorf("without a configured secret: status %d, want 302", got)
	}
}

func TestLogShowsTheRealClientAddress(t *testing.T) {
	const (
		router = "10.1.2.3:4567" // Heroku's router
		edge   = "172.68.1.1"    // Cloudflare
		client = "203.0.113.9"
		forged = "198.51.100.66"
	)
	for name, tc := range map[string]struct {
		xff     string
		headers map[string]string
	}{
		"through Cloudflare": {forged + "," + client + "," + edge, nil},
		"direct to Heroku":   {forged + "," + client, nil},
		"forged headers":     {client, map[string]string{"True-Client-IP": forged, "X-Real-IP": forged, "CF-Connecting-IP": forged}},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			previous := middleware.DefaultLogger
			middleware.DefaultLogger = middleware.RequestLogger(&middleware.DefaultLogFormatter{Logger: log.New(&out, "", 0), NoColor: true})
			defer func() { middleware.DefaultLogger = previous }()

			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			req.RemoteAddr = router
			req.Header.Set("X-Forwarded-For", tc.xff)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			testRouter().ServeHTTP(httptest.NewRecorder(), req)
			if line := out.String(); !strings.Contains(line, "from "+client+" ") || strings.Contains(line, forged) {
				t.Fatalf("log line %q, want client %s", line, client)
			}
		})
	}
}
