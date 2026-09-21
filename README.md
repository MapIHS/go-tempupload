# Go-TempUpload (S3 compatible)

Temporary file uploads for DigitalOcean Spaces, Cloudflare R2, AWS S3, and other S3-compatible storage. Clients upload directly to storage with a presigned PUT URL. Downloads redirect to presigned S3 URLs; file bytes never pass through this API.

## Run

```bash
cp .env.sample .env
# Fill in your storage credentials and bucket.
go mod download
go run .
```

Configuration:

| Variable | Description |
| --- | --- |
| `AWS_REGION` | Storage region, e.g. `sgp1`, `us-east-1`, or `auto` for R2 |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | Storage credentials; AWS's default credential chain also supports IAM roles |
| `AWS_SESSION_TOKEN` | Optional session token for temporary AWS credentials |
| `S3_BUCKET` | Required bucket name |
| `S3_ENDPOINT` | Storage API endpoint, e.g. `https://sgp1.digitaloceanspaces.com`; omit for AWS S3 |
| `S3_USE_PATH_STYLE` | Defaults to `false`; use `true` for providers requiring path-style URLs, such as local MinIO |
| `PRESIGN_EXPIRES_SECONDS` | URL lifetime, default `900`; allowed range `1`–`604800` |
| `PORT` | HTTP port, default `8000`; honors Heroku's assigned port |

Use an endpoint reachable by the clients, since they follow the signed URLs directly. Credentials need `s3:PutObject` and `s3:GetObject` permission for `uploads/*` in the bucket. Temporary credentials may expire before the configured URL lifetime. See [AWS presigned URL documentation](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html).

## API

The multipart `POST /upload` endpoint has been removed. Clients must request a URL through `POST /upload/presign` and then upload the raw bytes with PUT. Deploy the updated API and client together.

### Direct upload: `POST /upload/presign`

Send JSON metadata to obtain permission to upload a file of the declared size (1 byte to 32 MiB). This request does not upload or create an object.

```bash
curl --fail http://localhost:8000/upload/presign \
  -H 'Content-Type: application/json' \
  -d '{"filename":"photo.png","content_type":"image/png","size":1234}'
```

Example response (URL abbreviated):

```json
{
  "data": {
    "key": "uploads/<random>.png",
    "content_type": "image/png",
    "upload_url": "https://storage.example/bucket/uploads/<random>.png?X-Amz-...",
    "method": "PUT",
    "headers": {"Content-Length": ["1234"], "Content-Type": ["image/png"]},
    "expires_in": 900
  }
}
```

Upload the raw file bytes to `upload_url` with `method` and all returned `headers`. Header values are arrays, following Go's `http.Header` JSON representation. The content length and content type must match the signature. `content_type` defaults to `application/octet-stream`; it is supplied by the client, not detected from the file. In browsers, the browser sets `Content-Length` from the file body automatically.

Complete command-line example (requires `jq`):

```bash
file=photo.png
size=$(wc -c < "$file")
metadata=$(jq -n --arg filename "$(basename "$file")" --argjson size "$size" \
  '{filename: $filename, size: $size, content_type: "image/png"}')
response=$(curl --fail --silent --show-error http://localhost:8000/upload/presign \
  -H 'Content-Type: application/json' --data "$metadata")
url=$(jq -r '.data.upload_url' <<< "$response")
key=$(jq -r '.data.key' <<< "$response")
curl --fail --show-error --upload-file "$file" -H 'Content-Type: image/png' "$url"
# Fetch only after the PUT succeeds.
curl --fail --location "http://localhost:8000/file/$key" --output downloaded.png
```

For browser uploads, configure bucket CORS to permit your frontend origin, `PUT`/`GET`, and the returned headers. A frontend hosted on a different origin also needs CORS configured at the API's reverse proxy.

### Download: `GET /file/<key>`

Returns `302 Found` with a presigned GET URL in `Location` and `Cache-Control: no-store`. Clients must follow redirects (`curl -L`; Go's default HTTP client already does). File bytes, content type, range responses, and missing-object errors are served by storage. The API does not check whether an object exists before signing.

The API accepts only keys under `uploads/`. As before, it has no authentication: anyone who knows a file key can request a fresh URL. URL expiry does not delete the file or expire the `/file/<key>` link. Apply the bucket lifecycle below for automatic deletion.

### Health: `GET /health`

Returns `{"data":{"message":"OK"}}` without contacting storage.

## Docker and CI/CD

```bash
podman build -t go-tempupload .
podman run --rm --env-file .env -p 8000:8000 go-tempupload
# Docker accepts the same build/run commands.
```

[GitHub Actions](.github/workflows/ci.yml):

- Pull requests and pushes to `main`, plus manual runs: formatting, race tests, vet, Go build, Docker build, and a health smoke test with an arbitrary non-root UID and custom `PORT`.
- Pushes to `main`: publish the tested image to Heroku Container Registry and release it as the `web` process. PR and manual runs do not deploy.

Set these GitHub repository Actions secrets before pushing to `main`:

- `HEROKU_API_KEY`
- `HEROKU_APP_NAME`

Configure the storage environment variables above in the Heroku app's Config Vars. Heroku supplies `PORT`; credentials are not baked into the image. The workflow sets the app's stack to `container`. Ensure the app has a running `web` dyno. See [Heroku container deployment documentation](https://devcenter.heroku.com/articles/container-registry-and-runtime).

Local checks:

```bash
go test -race ./...
go vet ./...
go build -o /tmp/go-tempupload .
```

## Automatic deletion

The included `policy.xml` expires objects under `uploads/` after five days. Apply it with a configured `s3cmd`:

```bash
s3cmd setlifecycle policy.xml s3://Yourbucketname
```
