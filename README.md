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
| `API_KEYS` | Required for uploads. Random keys (`openssl rand -hex 32`, at least 32 characters) that clients send as `X-API-Key`. Separate several with commas to rotate. If empty, every upload gets `503`; downloads keep working |
| `CLOUDFLARE_ORIGIN_SECRET` | Optional. Serves only requests that carry this value as `X-Origin-Secret`; see [Lock the origin to Cloudflare](#lock-the-origin-to-cloudflare) |
| `PORT` | HTTP port, default `8000`; honors Heroku's assigned port |

Use an endpoint reachable by the clients, since they follow the signed URLs directly. Credentials need `s3:PutObject` and `s3:GetObject` permission for `uploads/*` in the bucket. Temporary credentials may expire before the configured URL lifetime. See [AWS presigned URL documentation](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html).

## API

The multipart `POST /upload` endpoint has been removed. Clients must request a URL through `POST /upload/presign` and then upload the raw bytes with PUT. Deploy the updated API and client together.

### Direct upload: `POST /upload/presign`

Send JSON metadata to obtain permission to upload a file of the declared size (1 byte to 32 MiB). This request does not upload or create an object. It needs a key from `API_KEYS` in the `X-API-Key` header; without one the answer is `401`. Keep the key on your server: anyone holding it can store files in your bucket.

```bash
curl --fail http://localhost:8000/upload/presign \
  -H "X-API-Key: $API_KEY" \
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
    "headers": {"Content-Length": ["1234"], "Content-Type": ["image/png"], "If-None-Match": ["*"]},
    "expires_in": 900
  }
}
```

Upload the raw file bytes to `upload_url` with `method` and all returned `headers`. Header values are arrays, following Go's `http.Header` JSON representation. All of them are signed, so storage rejects an upload that changes or omits one. `content_type` defaults to `application/octet-stream`; it is supplied by the client, not detected from the file. In browsers, the browser sets `Content-Length` from the file body automatically.

- `If-None-Match: *` makes the URL good for one upload: storage answers a second one with `412`.
- Only images, videos, and audio open in the browser. For any other type, SVG and HTML included, the headers contain `Content-Disposition: attachment`, so links download the file instead of displaying a page.
- The key keeps the extension of `filename` if it consists of 1 to 10 letters or digits; otherwise it ends in `.bin`.

Complete command-line example (requires `jq`):

```bash
file=photo.png
size=$(wc -c < "$file")
metadata=$(jq -n --arg filename "$(basename "$file")" --argjson size "$size" \
  '{filename: $filename, size: $size, content_type: "image/png"}')
response=$(curl --fail --silent --show-error http://localhost:8000/upload/presign \
  -H "X-API-Key: $API_KEY" -H 'Content-Type: application/json' --data "$metadata")
url=$(jq -r '.data.upload_url' <<< "$response")
key=$(jq -r '.data.key' <<< "$response")
jq -r '.data.headers | to_entries[] | "\(.key): \(.value[0])"' <<< "$response" |
  curl --fail --show-error --upload-file "$file" -H @- "$url"
# Fetch only after the PUT succeeds.
curl --fail --location "http://localhost:8000/file/$key" --output downloaded.png
```

For browser uploads, configure bucket CORS to permit your frontend origin, `PUT`/`GET`, and the returned headers. A frontend hosted on a different origin also needs CORS configured at the API's reverse proxy.

### Download: `GET /file/<key>`

Returns `302 Found` with a presigned GET URL in `Location` and `Cache-Control: no-store`. Clients must follow redirects (`curl -L`; Go's default HTTP client already does). File bytes, content type, range responses, and missing-object errors are served by storage. The API does not check whether an object exists before signing.

The API accepts only keys under `uploads/`. Downloads need no API key: anyone who knows a file key can request a fresh URL. URL expiry does not delete the file or expire the `/file/<key>` link. Apply the bucket lifecycle below for automatic deletion.

### Health: `GET /health`

Returns `{"data":{"message":"OK"}}` without contacting storage.

## Lock the origin to Cloudflare

When a Cloudflare domain points at a public origin such as `*.herokuapp.com`, anyone can skip Cloudflare's rules by calling the origin directly. To refuse that:

1. Create a secret with `openssl rand -hex 32`.
2. In the Cloudflare zone, add a **Request Header Transform Rule** for `http.host eq "your-upload-domain"` that uses **Set static** to set `X-Origin-Secret` to the secret.
3. Only then set `CLOUDFLARE_ORIGIN_SECRET` to the same value. In the other order every request except `/health` gets `403`.

To rotate, set `old,new` here, change the value in Cloudflare, then keep only `new`. Removing the variable lifts the lock.

## Docker and CI/CD

```bash
podman build -t go-tempupload .
podman run --rm --env-file .env -p 8000:8000 go-tempupload
# Docker accepts the same build/run commands.
```

[GitHub Actions](.github/workflows/ci.yml):

- Pull requests and pushes to `main`, plus manual runs: formatting, race tests, vet, Go build, Docker build, and a smoke test with an arbitrary non-root UID and custom `PORT`.
- Pushes to `main`: publish the tested image to Heroku Container Registry and release it as the `web` process. PR and manual runs do not deploy.
- Every week: `govulncheck`. If it fails, update Go or the dependencies and push; the running image does not update itself.

Set these GitHub repository Actions secrets before pushing to `main`:

- `HEROKU_API_KEY`
- `HEROKU_APP_NAME`

Configure the storage environment variables above in the Heroku app's Config Vars. Heroku supplies `PORT`; credentials are not baked into the image. Set the app's stack once with `heroku stack:set container`. Ensure the app has a running `web` dyno. See [Heroku container deployment documentation](https://devcenter.heroku.com/articles/container-registry-and-runtime).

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
