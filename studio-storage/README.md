# studio-storage

Server-side storage for Wanchuan Studio. It keeps each user's studio records
(assets, canvases, tasks, notifications, preferences) and media blobs as files
under one data directory, so studio data follows the account across devices.

```
browser ──(dashboard session)──> new-api gateway /api/studio/storage/* ──(shared token)──> studio-storage
```

Only the gateway talks to this service. The browser never reaches it and never
sees its token; the gateway authenticates the user and forwards with that
user's id. The service trusts whoever holds the token, so **do not expose it to
the internet**.

It is a separate Go module with no dependencies outside the standard library
and no database. It can run on a different server from the gateway.

## Quick setup

`setup.sh` does the steps below for you.

On the storage server (needs Docker with the Compose plugin, `curl`, `openssl`):

```sh
./setup.sh storage --bind <private address of this server>
```

It creates the token (kept in `studio-storage/.env`, mode 600), starts the
container, waits until it is healthy and prints what the gateway needs.
Options: `--port` (default 8080), `--quota-gb` (per account, default 5),
`--max-blob-mb` (default 512). Running it again keeps the existing token.

On the gateway server, with the token copied into a file:

```sh
./setup.sh gateway --url http://<storage address>:8080 --token-file token.txt --write-env /path/to/gateway/.env
```

It checks that this server can reach the service and that the token is
accepted, then sets `STUDIO_STORAGE_URL` and `STUDIO_STORAGE_TOKEN` in that
env file. The repository's root `docker-compose.yml` already passes both
variables to the gateway; restart the gateway afterwards.

## Local acceptance environment (testing only)

```sh
cp acceptance.env.example acceptance.env   # fill in the upstream URL, key, models and a password
./setup.sh acceptance up                   # add --rebuild after changing gateway or frontend code
./setup.sh acceptance status
./setup.sh acceptance down                 # stops everything and deletes its data
```

`up` starts a throwaway gateway (SQLite database under `.acceptance/`) and the
storage container, both on localhost only, creates the admin account, adds the
upstream as a channel, declares the image and video models so the studio lists
them, and prints the address to open. It needs Docker, Go, `curl`, `python3`
and `openssl`, plus Bun when the frontend has not been built yet.

`acceptance.env` holds a real upstream key and `.acceptance/` holds a database
containing it; both are ignored by git and excluded from the image build. Do
not expose this environment or copy these files to a shared place. Generating
images or videos in it is billed by the upstream for real.

## Build

```sh
cd studio-storage
docker build -t studio-storage .
```

Without Docker: `GOWORK=off go build -o studio-storage .` (Go 1.27.4 or newer).

## Run

```sh
export STUDIO_STORAGE_TOKEN="$(openssl rand -hex 32)"
docker compose up -d --build
```

or directly:

```sh
docker run -d --name studio-storage --restart unless-stopped \
  -e STUDIO_STORAGE_TOKEN="$STUDIO_STORAGE_TOKEN" \
  -v studio-storage-data:/data \
  -p 10.0.0.5:8080:8080 \
  studio-storage
```

Publish the port only on an address the gateway can reach (`10.0.0.5` above is
the storage server's private address). The compose example binds to
`127.0.0.1` unless `STUDIO_STORAGE_BIND` is set.

The container runs as uid/gid `65532`. A named volume gets the right ownership
automatically; for a bind mount, run `chown 65532:65532` on the host directory
first.

`GET /healthz` answers `{"status":"ok"}` without a token. The image's
`HEALTHCHECK` uses it.

### Settings

| Variable | Default | Meaning |
|---|---|---|
| `STUDIO_STORAGE_TOKEN` | (required) | Shared secret, at least 32 characters. The service refuses to start without it. |
| `STUDIO_STORAGE_DATA_DIR` | `/data` | Where records and blobs are kept. |
| `STUDIO_STORAGE_ADDR` | `:8080` | Listen address. |
| `STUDIO_STORAGE_MAX_RECORD_BYTES` | `2097152` (2 MiB) | Largest record. Larger → `413`. |
| `STUDIO_STORAGE_MAX_BLOB_BYTES` | `536870912` (512 MiB) | Largest blob. Larger → `413`. |
| `STUDIO_STORAGE_USER_QUOTA_BYTES` | `5368709120` (5 GiB) | Total per user, records and blobs together. Over it → `507`. |

Limits are plain byte counts.

## Point the gateway at it

Set these two variables on the new-api gateway and restart it:

```sh
STUDIO_STORAGE_URL=http://10.0.0.5:8080
STUDIO_STORAGE_TOKEN=<the same token>
```

With both set, `GET /api/studio/storage/status` reports `enabled: true` and the
studio stores its data through the gateway. With either one missing, or a URL
that is not `http`/`https`, the studio keeps working from browser-local storage
as before.

If you raise `STUDIO_STORAGE_MAX_RECORD_BYTES` here, set the same variable on
the gateway: it applies the record limit too, with the same 2 MiB default.

A reverse proxy in front of the gateway must allow request bodies as large as
the blob limit on `/api/studio/storage/blobs/`.

## TLS

The service speaks plain HTTP. Protecting the link between gateway and service
is the operator's job: keep both on a private network, or put a TLS reverse
proxy in front of the service and use an `https://` `STUDIO_STORAGE_URL`. The
token travels in a header on every request, so do not send it over an
untrusted network unencrypted.

## Backup and restore

All state is the data volume. To back up, copy it:

```sh
docker run --rm -v studio-storage-data:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/studio-storage-data.tgz -C /data .
```

A copy taken while the service runs is usable — files are replaced by atomic
rename, never rewritten in place — but a record and its blob may come from
slightly different moments. Stop the container first for an exact snapshot.
To restore, unpack the archive into an empty volume and start the service.
Per-user usage is recomputed from the files on first access after a start.

## What is on disk

```
/data/users/<uid>/records/<collection>/<sha256 of record id>.json
/data/users/<uid>/blobs/<sha256 of blob key>.blob
```

A record file is the record's JSON as it was uploaded. A blob file is a
256-byte header carrying the media type, followed by the blob's bytes. File
names are hashes, so no client-supplied text is ever used as a path. To remove
one user's data, delete `users/<uid>` while the service is stopped.

## HTTP API

Every route except `/healthz` needs `Authorization: Bearer <token>`.

| Method | Path | Result |
|---|---|---|
| GET | `/healthz` | `200 {"status":"ok"}` |
| GET | `/v1/users/{uid}/records/{collection}` | `200 {"items":[...]}` |
| PUT | `/v1/users/{uid}/records/{collection}/{id}` | body: one JSON object. `204` |
| DELETE | `/v1/users/{uid}/records/{collection}/{id}` | `204`, also when absent |
| PUT | `/v1/users/{uid}/blobs/{key}` | body: raw bytes, `Content-Type` `image/*`, `video/*` or `audio/*`. `204` |
| GET | `/v1/users/{uid}/blobs/{key}` | `200` with the stored `Content-Type`; `Range` supported; `404` when absent |
| DELETE | `/v1/users/{uid}/blobs/{key}` | `204`, also when absent |
| GET | `/v1/users/{uid}/usage` | `200 {"bytes":N,"limit":N}` |

`uid` is a positive decimal integer. `collection` is one of `assets`,
`canvases`, `tasks`, `notifications`, `preferences`. `id` and `key` are 1–128
characters of `A-Z a-z 0-9 _ . : -`, and not `.` or `..`. Anything else is
`400`. Errors are `{"error":{"code":"...","message":"..."}}`; other statuses
are `401` (token), `413` (too large), `415` (media type), `507`
(`quota_exceeded`).

## Develop

```sh
GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```
