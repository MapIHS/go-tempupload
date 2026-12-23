package routes

import (
	"net/http"
	"time"

	"github.com/MapIHS/tempuploud/helpers"
	"github.com/MapIHS/tempuploud/types"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Options configures the HTTP routes.
type Options struct {
	Upload *Upload
	// APIKeys may request uploads. Without any, uploads are refused.
	APIKeys []string
	// OriginSecrets prove that a request came through our Cloudflare zone.
	// Without any, direct requests are served as well.
	OriginSecrets []string
}

// NewRouter builds the complete HTTP handler.
func NewRouter(opts Options) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.ClientIPFromXFF(trustedProxies...))
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(requireOriginSecret(opts.OriginSecrets))

	r.NotFound(helpers.WriteNotFound)
	r.MethodNotAllowed(helpers.WriteMethodNotAllowed)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		helpers.WriteDATA(w, http.StatusOK, types.Message{Message: "OK"})
	})
	r.With(requireAPIKey(opts.APIKeys)).Post("/upload/presign", opts.Upload.HandlePresignUpload)
	r.Get("/file/*", opts.Upload.HandleGetFile)
	return r
}
