package routes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MapIHS/tempuploud/helpers"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-chi/chi/v5"
)

// linkSafeExt keeps spaces, "#", "?" and the like out of keys: clients paste
// them into links unescaped, and chat apps cut the link at such a character.
var linkSafeExt = regexp.MustCompile(`^\.[a-z0-9]{1,10}$`)

type Upload struct {
	Bucket    string
	Presigner *s3.PresignClient
	Expires   time.Duration
	MaxUpload int64
	KeyPrefix string
}

func NewUploadRoute(app *Upload) *Upload {
	return &Upload{
		Bucket:    app.Bucket,
		Presigner: app.Presigner,
		Expires:   app.Expires,
		MaxUpload: app.MaxUpload,
		KeyPrefix: app.KeyPrefix,
	}
}

func (u *Upload) buildObjectKey(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if !linkSafeExt.MatchString(ext) {
		ext = ".bin"
	}

	prefix := u.KeyPrefix
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	return fmt.Sprintf("%s%s%s", prefix, helpers.RandomHex(16), ext)
}

func (u *Upload) HandleGetFile(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "*")
	if key == "" {
		helpers.WriteError(w, http.StatusBadRequest, "Missing key")
		return
	}

	if u.KeyPrefix != "" {
		p := u.KeyPrefix
		if !strings.HasSuffix(p, "/") {
			p += "/"
		}
		if !strings.HasPrefix(key, p) {
			helpers.WriteError(w, http.StatusForbidden, "Not Access")
			return
		}
	}

	out, err := u.Presigner.PresignGetObject(r.Context(), &s3.GetObjectInput{
		Bucket: aws.String(u.Bucket),
		Key:    aws.String(key),
	}, func(o *s3.PresignOptions) {
		o.Expires = u.Expires
	})

	if err != nil {
		helpers.WriteError(w, http.StatusInternalServerError, "Failed to create download URL")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, out.URL, http.StatusFound)
}

// opensInline reports whether a browser may display the file. Everything else
// is downloaded: a page or script opened from our link would be free hosting
// for phishing. SVG and other XML can contain scripts.
func opensInline(mediaType string) bool {
	if mediaType == "application/ogg" {
		return true
	}
	kind, subtype, _ := strings.Cut(mediaType, "/")
	return (kind == "image" || kind == "video" || kind == "audio") && !strings.HasSuffix(subtype, "xml")
}

// HandlePresignUpload lets clients upload bytes directly to storage.
func (u *Upload) HandlePresignUpload(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		helpers.WriteError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var input struct {
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Size        int64  `json:"size"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&input)
	if err == nil {
		var extra any
		if trailingErr := decoder.Decode(&extra); trailingErr != io.EOF {
			err = trailingErr
			if err == nil {
				err = errors.New("multiple JSON values")
			}
		}
	}
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		helpers.WriteError(w, status, "Invalid JSON request")
		return
	}
	input.Filename = strings.TrimSpace(input.Filename)
	if input.Filename == "" || len(input.Filename) > 255 || strings.ContainsAny(input.Filename, "/\\\r\n\x00") || input.Filename == "." || input.Filename == ".." {
		helpers.WriteError(w, http.StatusBadRequest, "filename must be a file name of at most 255 bytes")
		return
	}
	if input.Size <= 0 {
		helpers.WriteError(w, http.StatusBadRequest, "size must be a positive number of bytes")
		return
	}
	if input.Size > u.MaxUpload {
		helpers.WriteError(w, http.StatusRequestEntityTooLarge, "File exceeds upload limit")
		return
	}
	if input.ContentType == "" {
		input.ContentType = "application/octet-stream"
	}
	storedType, _, err := mime.ParseMediaType(input.ContentType)
	if err != nil || strings.ContainsAny(input.ContentType, "\r\n") {
		helpers.WriteError(w, http.StatusBadRequest, "Invalid content_type")
		return
	}
	key := u.buildObjectKey(input.Filename)
	object := &s3.PutObjectInput{
		Bucket:        aws.String(u.Bucket),
		Key:           aws.String(key),
		ContentType:   aws.String(input.ContentType),
		ContentLength: aws.Int64(input.Size),
		// The URL stays valid after the upload; storage then refuses a second
		// write, so a shared link cannot change its content.
		IfNoneMatch: aws.String("*"),
	}
	if !opensInline(storedType) {
		object.ContentDisposition = aws.String("attachment")
	}
	// Every header above is signed, so an uploader cannot leave one out.
	out, err := u.Presigner.PresignPutObject(r.Context(), object, func(o *s3.PresignOptions) {
		o.Expires = u.Expires
	})
	if err != nil {
		helpers.WriteError(w, http.StatusInternalServerError, "Failed to create upload URL")
		return
	}
	headers := out.SignedHeader.Clone()
	// The URL supplies Host; HTTP clients set it from the destination.
	headers.Del("Host")
	headers.Set("Content-Type", input.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	helpers.WriteDATA(w, http.StatusOK, map[string]any{
		"key":          key,
		"content_type": input.ContentType,
		"upload_url":   out.URL,
		"method":       out.Method,
		"headers":      headers,
		"expires_in":   int64(u.Expires / time.Second),
	})
}
