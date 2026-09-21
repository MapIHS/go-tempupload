package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/MapIHS/tempuploud/helpers"
	"github.com/MapIHS/tempuploud/routes"
	"github.com/MapIHS/tempuploud/types"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/subosito/gotenv"
)

func init() {
	gotenv.Load()
}
func main() {
	ctx := context.Background()

	region := os.Getenv("AWS_REGION")
	bucket := os.Getenv("S3_BUCKET")
	if bucket == "" {
		log.Fatal("S3_BUCKET is required")
	}
	expires := 15 * time.Minute
	if value := os.Getenv("PRESIGN_EXPIRES_SECONDS"); value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds < 1 || seconds > 604800 {
			log.Fatal("PRESIGN_EXPIRES_SECONDS must be between 1 and 604800")
		}
		expires = time.Duration(seconds) * time.Second
	}
	usePathStyle := false
	if value := os.Getenv("S3_USE_PATH_STYLE"); value != "" {
		var err error
		usePathStyle, err = strconv.ParseBool(value)
		if err != nil {
			log.Fatal("S3_USE_PATH_STYLE must be a boolean")
		}
	}

	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))

	if err != nil {
		panic(err)
	}

	s3Client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint := os.Getenv("S3_ENDPOINT"); endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = usePathStyle
	})

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	r.NotFound(helpers.WriteNotFound)
	r.MethodNotAllowed(helpers.WriteMethodNotAllowed)

	up := routes.NewUploadRoute(&routes.Upload{
		Bucket:    bucket,
		Presigner: s3.NewPresignClient(s3Client),
		Expires:   expires,
		MaxUpload: 32 << 20,
		KeyPrefix: "uploads/",
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		helpers.WriteDATA(w, http.StatusOK, types.Message{Message: "OK"})
	})

	r.Post("/upload/presign", up.HandlePresignUpload)
	r.Get("/file/*", up.HandleGetFile)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8000"
	}
	addr := fmt.Sprintf(":%s", port)
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, r))
}
