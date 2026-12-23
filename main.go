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
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

	apiKeys, err := helpers.ParseSecrets("API_KEYS", os.Getenv("API_KEYS"))
	if err != nil {
		log.Fatal(err)
	}
	if len(apiKeys) == 0 {
		log.Print("API_KEYS is not set: uploads are disabled")
	}
	originSecrets, err := helpers.ParseSecrets("CLOUDFLARE_ORIGIN_SECRET", os.Getenv("CLOUDFLARE_ORIGIN_SECRET"))
	if err != nil {
		log.Fatal(err)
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

	handler := routes.NewRouter(routes.Options{
		Upload: routes.NewUploadRoute(&routes.Upload{
			Bucket:    bucket,
			Presigner: s3.NewPresignClient(s3Client),
			Expires:   expires,
			MaxUpload: 32 << 20,
			KeyPrefix: "uploads/",
		}),
		APIKeys:       apiKeys,
		OriginSecrets: originSecrets,
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8000"
	}
	addr := fmt.Sprintf(":%s", port)
	log.Printf("listening on %s", addr)
	log.Fatal(newServer(addr, handler).ListenAndServe())
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      35 * time.Second,
		// Heroku's router reuses idle connections for 90 seconds; closing them
		// sooner would race with its next request.
		IdleTimeout:    95 * time.Second,
		MaxHeaderBytes: 64 << 10,
	}
}
